// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package securedir

// What an elevated administrator may and may not do with what securedir
// protects: the privileges it holds, the read-control grant on a key kept
// from Administrators, and opens that never ask to read a file's content.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The walk and the Files check judge a file from its descriptor alone, so they
// must open it without FILE_READ_DATA (or SYNCHRONIZE, which an RC-only grant
// lacks): an elevated console verifying a key kept from Administrators holds
// neither. A deny ACE for the caller makes any such request fail.
func TestVerifyNeverAsksToReadAFile(t *testing.T) {
	user := currentUserSID(t)
	dir := filepath.Join(t.TempDir(), "data")
	if err := Ensure(dir, userOpts(t)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "sub", "server.key")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	setDACL(t, file, "D:P(D;;0x100001;;;"+user+")(A;;FA;;;SY)(A;;FA;;;"+user+")")
	// Go opens with FILE_FLAG_BACKUP_SEMANTICS, so an enabled backup
	// privilege (an elevated ssh session has it) would read past the deny.
	t.Cleanup(setPrivilege(t, "SeBackupPrivilege", false))
	if _, err := os.ReadFile(file); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("reading the file = %v, want permission denied: the deny ACE does not bite", err)
	}

	opts := userOpts(t)
	opts.Files = []string{filepath.Join("sub", "server.key")}
	if err := Verify(dir, opts); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestEnsureOwnsWhatItCreatesAsAdministratorsWhenElevated(t *testing.T) {
	if !canOwnAsAdministrators() {
		t.Skip("the test process is not an elevated administrator")
	}
	leaf := filepath.Join(t.TempDir(), "a", "data")
	if err := Ensure(leaf, userOpts(t)); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	for _, dir := range []string{leaf, filepath.Dir(leaf)} {
		if d, _ := readNamed(t, dir); d.owner != sidAdministrators {
			t.Errorf("%s is owned by %s; want %s", dir, d.owner, sidAdministrators)
		}
	}
	if err := Ensure(leaf, userOpts(t)); err != nil {
		t.Errorf("second Ensure: %v", err)
	}
	if err := Verify(leaf, userOpts(t)); err != nil {
		t.Errorf("Verify: %v", err)
	}
}

// setPrivilege enables or disables a privilege the process token holds and
// returns a func that puts back exactly the state it found.
func setPrivilege(t *testing.T, name string, enabled bool) (restore func()) {
	t.Helper()
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid); err != nil {
		t.Fatalf("lookup %s: %v", name, err)
	}
	var attributes uint32
	if enabled {
		attributes = windows.SE_PRIVILEGE_ENABLED
	}
	previous := adjustPrivileges(t, &windows.Tokenprivileges{
		PrivilegeCount: 1,
		Privileges:     [1]windows.LUIDAndAttributes{{Luid: luid, Attributes: attributes}},
	})
	return func() {
		t.Helper()
		// PreviousState lists only the privileges the call changed: an
		// empty one means the privilege was already as asked.
		if previous.PrivilegeCount > 0 {
			adjustPrivileges(t, &previous)
		}
	}
}

// adjustPrivileges applies privileges to the process token and returns the
// prior state of each one it changed.
func adjustPrivileges(t *testing.T, privileges *windows.Tokenprivileges) windows.Tokenprivileges {
	t.Helper()
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		t.Fatalf("open process token: %v", err)
	}
	defer token.Close()
	var previous windows.Tokenprivileges
	var size uint32
	if err := windows.AdjustTokenPrivileges(token, false, privileges, uint32(unsafe.Sizeof(previous)), &previous, &size); err != nil {
		t.Fatalf("adjust token privileges: %v", err)
	}
	return previous
}

// serviceOwned hands path to SYSTEM and sets its DACL, as a service running as
// SYSTEM would have left it, then gives the restore privilege back so nothing
// after this runs with more than an elevated administrator's rights.
func serviceOwned(t *testing.T, path, dacl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(dacl)
	if err != nil {
		t.Fatalf("parse %q: %v", dacl, err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	system, err := windows.StringToSid(sidSystem)
	if err != nil {
		t.Fatal(err)
	}
	defer setPrivilege(t, "SeRestorePrivilege", true)()
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		system, nil, acl, nil)
	if err != nil {
		t.Fatalf("hand %s to SYSTEM: %v", path, err)
	}
}

// The service writes its private key with ExcludeAdministrators, and an
// elevated console (`setup link`) then verifies the data directory holding it.
// Read-control is all Administrators get: enough to read the key's owner and
// DACL, which Verify needs, and not enough to read the key.
func TestExcludedKeyIsVerifiableButNotReadableByAnElevatedAdministrator(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an elevated administrator")
	}
	programData := os.Getenv("ProgramData")
	if programData == "" {
		t.Skip("ProgramData is not set")
	}
	root, err := os.OpenRoot(programData)
	if err != nil {
		t.Skipf("cannot open %s: %v", programData, err)
	}
	t.Cleanup(func() { _ = root.Close() })
	name := fmt.Sprintf("securedir-key-test-%d", os.Getpid())
	dir := filepath.Join(programData, name)
	t.Cleanup(func() { _ = root.RemoveAll(name) })
	if err = Ensure(dir, Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	keyOpts := Options{ExcludeAdministrators: true}
	key := filepath.Join(dir, "server.key")
	if err = WriteFile(key, []byte("private"), keyOpts); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	d, _ := readNamed(t, key)
	if !hasAdminReadControl(d) {
		t.Fatalf("WriteFile left %+v; want the Administrators read-control ACE", d.aces)
	}
	serviceOwned(t, key, "D:P(A;;FA;;;SY)(A;;RC;;;BA)")

	if _, err = windows.GetNamedSecurityInfo(key, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION); err != nil {
		t.Fatalf("an elevated administrator cannot read the key's descriptor: %v", err)
	}
	handle, err := windows.CreateFile(windows.StringToUTF16Ptr(key), windows.FILE_READ_DATA,
		windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err == nil {
		_ = windows.CloseHandle(handle)
		t.Fatal("an elevated administrator opened the key for FILE_READ_DATA")
	}
	expectErr(t, err, windows.ERROR_ACCESS_DENIED)
	if err = Verify(dir, Options{Files: []string{"server.key"}}); err != nil {
		t.Fatalf("Verify as an elevated administrator: %v", err)
	}
	if stale, staleErr := NeedsAdminReadControl(key, keyOpts); staleErr != nil || stale {
		t.Fatalf("NeedsAdminReadControl = %v, %v; want false, nil", stale, staleErr)
	}

	// The key as WriteFile left it before: SYSTEM alone. This is the failure
	// `trellisd setup link` hit.
	serviceOwned(t, key, "D:P(A;;FA;;;SY)")
	if err = Verify(dir, Options{}); err == nil {
		t.Fatal("Verify judged a key it cannot read the descriptor of")
	}
}

// OpenFile with ExcludeAdministrators refuses a key that grants Administrators
// anything beyond read-control, and NeedsAdminReadControl tells a key written
// before the ACE from a current one.
func TestExcludedKeyGrants(t *testing.T) {
	user := currentUserSID(t)
	dir := filepath.Join(t.TempDir(), "data")
	opts := userOpts(t)
	if err := Ensure(dir, opts); err != nil {
		t.Fatal(err)
	}
	keyOpts := opts
	keyOpts.ExcludeAdministrators = true
	key := filepath.Join(dir, "server.key")
	if err := WriteFile(key, []byte("private"), keyOpts); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		dacl  string
		stale bool
		want  error
	}{
		{name: "current", dacl: "D:P(A;;FA;;;SY)(A;;FA;;;" + user + ")(A;;RC;;;BA)"},
		{name: "written before read-control", dacl: "D:P(A;;FA;;;SY)(A;;FA;;;" + user + ")", stale: true},
		{name: "Administrators may read it", dacl: "D:P(A;;FA;;;SY)(A;;FA;;;" + user + ")(A;;FR;;;BA)", want: ErrUnsafeAccess},
		{name: "Administrators hold full control", dacl: "D:P(A;;FA;;;SY)(A;;FA;;;" + user + ")(A;;FA;;;BA)", want: ErrUnsafeAccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setDACL(t, key, tc.dacl)
			stale, err := NeedsAdminReadControl(key, keyOpts)
			expectErr(t, err, tc.want)
			if err == nil && stale != tc.stale {
				t.Fatalf("NeedsAdminReadControl = %v; want %v", stale, tc.stale)
			}
			file, err := OpenFile(key, os.O_RDONLY, keyOpts)
			if err == nil {
				_ = file.Close()
			}
			expectErr(t, err, tc.want)
		})
	}
}
