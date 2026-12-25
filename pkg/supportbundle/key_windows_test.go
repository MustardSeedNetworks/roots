// SPDX-License-Identifier: BUSL-1.1

package supportbundle_test

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/windowstest"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/supportbundle"
)

// systemKey is a key as the LocalSystem service leaves it: SYSTEM owns it, and
// Administrators may read its access control and nothing else.
const systemKey = "O:SYD:P(A;;FA;;;SY)(A;;RC;;;BA)"

// serviceTree is a data directory holding a live key of the service's, opened
// by an elevated administrator.
func serviceTree(t *testing.T) *os.Root {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an elevated administrator")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.key"), []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := securedir.EnableBackupPrivileges(); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString(systemKey)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, ownerErr := sd.Owner()
	dacl, _, daclErr := sd.DACL()
	if err = errors.Join(ownerErr, daclErr); err != nil {
		t.Fatal(err)
	}
	err = windows.SetNamedSecurityInfo(filepath.Join(dir, "server.key"), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	windowstest.DropBackupPrivileges(t)
	if _, err = root.Lstat("server.key"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("inspecting the key = %v, want permission denied, or this proves nothing", err)
	}
	return root
}

// sddl is the owner and access list of name, without the auto-inherited flag:
// it only records that Windows computed the list, and grants nothing.
func sddl(t *testing.T, root *os.Root, name string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(filepath.Join(root.Name(), name), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(sd.String(), "D:PAI", "D:P", 1)
}

func content(t *testing.T, root *os.Root, name string) string {
	t.Helper()
	file, err := securedir.OpenForBackup(root, name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestBackupReadsAKeyKeptFromAdministrators(t *testing.T) {
	root := serviceTree(t)
	var archive bytes.Buffer
	backup := supportbundle.NewBackup(&archive)
	if err := backup.AddFile("server.key", root, "server.key"); err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	if err := backup.Close(); err != nil {
		t.Fatal(err)
	}
	var got string
	limits := supportbundle.Limits{Entries: 1, EntryBytes: 1 << 10, TotalBytes: 1 << 10}
	err := supportbundle.Read(&archive, limits, func(entry supportbundle.Entry) error {
		data, readErr := io.ReadAll(entry.Body)
		got = string(data)
		return readErr
	})
	if err != nil || got != "live" {
		t.Fatalf("archived %q, %v", got, err)
	}
}

func TestSwapReplacesAKeyKeptFromAdministrators(t *testing.T) {
	root := serviceTree(t)
	swap := newSwap(t, root.Name())
	defer swap.Abort()
	if err := swap.WriteKey(root, "server.key", strings.NewReader("restored"), securedir.Options{}); err != nil {
		t.Fatalf("WriteKey: %v", err)
	}
	if err := swap.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if got := content(t, root, "server.key"); got != "restored" {
		t.Errorf("key = %q", got)
	}
	if got := sddl(t, root, "server.key"); got != "O:BAD:P(A;;FA;;;SY)(A;;RC;;;BA)" {
		t.Errorf("restored key's access control = %s", got)
	}
	entries, err := os.ReadDir(root.Name())
	if err != nil || len(entries) != 1 {
		t.Errorf("left %v, %v; want only the key", entries, err)
	}
}

// A commit that fails after the key was replaced puts the live one back, with
// the service's own access control.
func TestFailedSwapPutsTheKeyBackAsItWas(t *testing.T) {
	root := serviceTree(t)
	const before = systemKey
	if err := root.WriteFile("busy", []byte("busy"), 0o600); err != nil {
		t.Fatal(err)
	}
	swap := newSwap(t, root.Name())
	defer swap.Abort()
	if err := swap.WriteKey(root, "server.key", strings.NewReader("restored"), securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := swap.Write(root, "busy", strings.NewReader("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Opened without delete sharing, the second file cannot be moved aside.
	name, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), "busy"))
	if err != nil {
		t.Fatal(err)
	}
	held, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = swap.Commit()
	_ = windows.CloseHandle(held)
	if err == nil {
		t.Fatal("Commit replaced a file held open, so this proves nothing")
	}
	if got := content(t, root, "server.key"); got != "live" {
		t.Errorf("key = %q, want the live one", got)
	}
	if got := sddl(t, root, "server.key"); got != before {
		t.Errorf("key's access control = %s, want %s", got, before)
	}
}
