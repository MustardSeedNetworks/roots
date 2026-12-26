// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/windows"
)

// A file an elevated command creates with a plain write belongs to
// Administrators, even in a shell that would give it to the administrator.
func TestOwnFilesAsAdministrators(t *testing.T) {
	if !canOwnAsAdministrators() {
		t.Skip("the test process is not an elevated administrator")
	}
	user, err := windows.StringToSid(currentUserSID(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = setDefaultOwner(user); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	owned := func(name string) string {
		path := filepath.Join(dir, name)
		if writeErr := os.WriteFile(path, nil, 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
		desc, _ := readNamed(t, path)
		return desc.owner
	}
	if got := owned("before"); got != currentUserSID(t) {
		t.Fatalf("a file belongs to %s before the call, want the user, so this proves nothing", got)
	}
	if err = OwnFilesAsAdministrators(); err != nil {
		t.Fatal(err)
	}
	if got := owned("after"); got != sidAdministrators {
		t.Errorf("a file belongs to %s after the call, want Administrators", got)
	}
}

// A key an elevated administrator restores has the access control the service
// gives its own, and the service's checks accept it.
func TestCreateKeyIsTheServices(t *testing.T) {
	if !canOwnAsAdministrators() {
		t.Skip("the test process is not an elevated administrator")
	}
	dir := filepath.Join(t.TempDir(), "data")
	if err := Ensure(dir, userOpts(t)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "certs"), 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, err := CreateKey(root, "certs/server.key", Options{})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if _, err = file.WriteString("key"); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}

	desc, control := readNamed(t, filepath.Join(dir, "certs", "server.key"))
	set, err := newTrustSet(Options{ExcludeAdministrators: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = set.checkPrivateFile(desc); err != nil || !slices.Contains(desc.aces, adminReadControl) {
		t.Errorf("the service would refuse the key: %v (%+v)", err, desc)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Error("the key inherits its directory's access control")
	}
	if _, err = CreateKey(root, "certs/server.key", Options{}); !errors.Is(err, fs.ErrExist) {
		t.Errorf("CreateKey over a key = %v, want ErrExist", err)
	}

	// The administrator reads it back only through the backup privilege.
	restore := setPrivilege(t, "SeBackupPrivilege", false)
	if _, err = root.Open("certs/server.key"); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("plain open = %v, want permission denied", err)
	}
	restore()
	backup, err := OpenForBackup(root, "certs/server.key")
	if err != nil {
		t.Fatalf("OpenForBackup: %v", err)
	}
	defer backup.Close()
	got := make([]byte, 3)
	if _, err = backup.Read(got); err != nil || string(got) != "key" {
		t.Errorf("read %q, %v", got, err)
	}
}
