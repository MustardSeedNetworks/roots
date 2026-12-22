// SPDX-License-Identifier: BUSL-1.1

package securedir_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

func TestCreateFileWritesANewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.tar.gz")
	file, err := securedir.CreateFile(path)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	if _, err = file.WriteString("archive"); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if got, readErr := os.ReadFile(path); readErr != nil || string(got) != "archive" { // #nosec G304 -- test fixture
		t.Fatalf("read back %q, %v", got, readErr)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Errorf("mode = %o, want 600", perm)
	}
	if err = os.Remove(path); err != nil {
		t.Errorf("remove: %v", err)
	}
}

// A relative path is what a command line usually gives.
func TestCreateFileTakesARelativePath(t *testing.T) {
	t.Chdir(t.TempDir())
	file, err := securedir.CreateFile("backup.tar.gz")
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat("backup.tar.gz"); err != nil {
		t.Error(err)
	}
}

func TestCreateFileNeverReplacesAnything(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing")
	if err := os.WriteFile(existing, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{existing, link} {
		if file, err := securedir.CreateFile(path); !errors.Is(err, fs.ErrExist) {
			t.Errorf("CreateFile(%s) = %v, %v; want ErrExist", filepath.Base(path), file, err)
		}
	}
	if got, err := os.ReadFile(existing); err != nil || string(got) != "kept" { // #nosec G304 -- test fixture
		t.Errorf("existing file = %q, %v", got, err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the link was followed: %v", err)
	}
	if _, err := securedir.CreateFile(filepath.Join(dir, "missing", "f")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("CreateFile in a missing directory = %v, want ErrNotExist", err)
	}
}
