// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/windowstest"
)

// sharedDir is a directory whose ACL lets every local user read what is
// created in it, as a folder an operator shares does.
func sharedDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	setDACL(t, dir, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;"+currentUserSID(t)+")(A;OICI;0x1200a9;;;WD)")
	return dir
}

func createdIn(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "created")
	file, err := CreateFile(path, nil)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	if _, err = file.WriteString("secret"); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCreateFileTakesNothingFromItsDirectory(t *testing.T) {
	desc, control := readNamed(t, createdIn(t, sharedDir(t)))
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Error("the file inherits its directory's access control")
	}
	want := []string{"0x0:" + sidSystem, "0x0:" + sidAdministrators, "0x0:" + currentUserSID(t)}
	got := grantees(desc)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("access granted to %v, want %v", got, want)
	}
}

// The proof that matters: another user of the machine, who can read an
// ordinary file in the same directory, cannot open this one.
func TestCreateFileIsClosedToAnotherUser(t *testing.T) {
	dir := sharedDir(t)
	ordinary := filepath.Join(dir, "ordinary")
	if err := os.WriteFile(ordinary, []byte("shared"), 0o600); err != nil {
		t.Fatal(err)
	}
	private := createdIn(t, dir)

	windowstest.AsAnotherUser(t, func() {
		if _, err := os.ReadFile(ordinary); err != nil {
			t.Errorf("the other user cannot read an ordinary file, so this proves nothing: %v", err)
		}
		if _, err := os.ReadFile(private); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("the other user's read = %v, want permission denied", err)
		}
	})
}

// A file already there may be open to everyone, by its directory's ACL or its
// own; its replacement is not.
func TestReplaceFileDropsALooserACL(t *testing.T) {
	dir := sharedDir(t)
	path := filepath.Join(dir, "map.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	windowstest.AsAnotherUser(t, func() {
		if _, err := os.ReadFile(path); err != nil {
			t.Errorf("the other user cannot read the old file, so this proves nothing: %v", err)
		}
	})
	if err := ReplaceFile(path, nil, func(w io.Writer) error {
		_, err := io.WriteString(w, "secret")
		return err
	}); err != nil {
		t.Fatalf("ReplaceFile: %v", err)
	}
	if _, control := readNamed(t, path); control&windows.SE_DACL_PROTECTED == 0 {
		t.Error("the file inherits its directory's access control")
	}
	windowstest.AsAnotherUser(t, func() {
		if _, err := os.ReadFile(path); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("the other user's read = %v, want permission denied", err)
		}
	})
}
