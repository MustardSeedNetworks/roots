// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func setDACL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

func readSDDL(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

func letAnyoneWrite(t *testing.T, dir string) {
	t.Helper()
	setDACL(t, dir, "D:(A;OICI;FA;;;WD)")
}

// The data directory's parent may let any user add entries, as %ProgramData%
// does. The staging directory and the rollback point take nothing from it.
func TestRollbackPointIsPrivateUnderAnOpenParent(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	parent := filepath.Dir(f.dataDir)
	user := update.TestDataDirTrust(t).ExtraTrustedSIDs[0]
	// SYSTEM, Administrators and the test's user in full. In the parent,
	// Everyone may add files and directories too, and would have new ones in
	// full; the data directory is private, as the installer makes it.
	trusted := "D:(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + user + ")"
	setDACL(t, parent, trusted+"(A;OICIIO;FA;;;WD)(A;;0x120116;;;WD)")
	setDACL(t, f.dataDir, trusted)
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatalf("update: %v", err)
	}
	canonical, err := securedir.Canonical(rollbackDir(f), f.updater.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	trust := f.updater.DataDirTrust
	trust.Files = []string{"point.json", "state", "previous", "next"}
	if err = securedir.Verify(canonical, trust); err != nil {
		t.Fatalf("the rollback point is not a private tree: %v", err)
	}
}

// A TLS key kept from Administrators comes back from a rollback with the owner
// and access control it had: a looser key would be refused by the service.
func TestRollbackKeepsAKeysAccessControl(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	key := filepath.Join(f.dataDir, "server.key")
	if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	user := update.TestDataDirTrust(t).ExtraTrustedSIDs[0]
	setDACL(t, key, "D:P(A;;FA;;;SY)(A;;RC;;;BA)(A;;FA;;;"+user+")")
	want := readSDDL(t, key)

	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatalf("update: %v", err)
	}
	f.updater.Running = "0.29.0"
	requestRollback(t, f.dataDir)
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
		t.Fatalf("rollback = %q, %v", got, err)
	}
	if got := readSDDL(t, key); got != want {
		t.Fatalf("key access control after the rollback = %s, want %s", got, want)
	}
}

// An administrator can copy a key that grants Administrators nothing but
// read-control, through the backup privilege.
func TestCopyStateReadsAKeyKeptFromAdministrators(t *testing.T) {
	if !update.Privileged() {
		t.Skip("needs an elevated token")
	}
	f := newFixture(t, "0.28.0", "v0.29.0")
	key := filepath.Join(f.dataDir, "server.key")
	if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	setDACL(t, key, "D:P(A;;FA;;;SY)(A;;RC;;;BA)")
	copied := filepath.Join(t.TempDir(), "copy")
	if err := update.CopyState(f.dataDir, copied); err != nil {
		t.Fatalf("CopyState: %v", err)
	}
	if got, want := readSDDL(t, filepath.Join(copied, "server.key")), readSDDL(t, key); got != want {
		t.Fatalf("copied key access control = %s, want %s", got, want)
	}
}
