// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// holdOpen opens path as a virus scanner does, sharing it for reading alone, and
// returns what closes it.
func holdOpen(t *testing.T, path string) func() {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return func() { _ = windows.CloseHandle(handle) }
}

func TestRenameWaitsForAFileInUse(t *testing.T) {
	for name, move := range map[string]string{"the file": "widget.exe", "its directory": "."} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "release")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			held := filepath.Join(dir, "widget.exe")
			if err := os.WriteFile(held, []byte("new"), 0o600); err != nil {
				t.Fatal(err)
			}
			from := filepath.Join(dir, move)
			release := holdOpen(t, held)
			if err := os.Rename(from, from+".old"); err == nil {
				release()
				t.Fatal("the rename worked while the file was open, so this test shows nothing")
			}
			time.AfterFunc(300*time.Millisecond, release)
			if err := rename(from, from+".old"); err != nil {
				t.Errorf("rename once the file was free: %v", err)
			}
		})
	}
}

func TestRenameDurablyMovesAndWaits(t *testing.T) {
	from := filepath.Join(t.TempDir(), "disposable.json")
	if err := os.WriteFile(from, []byte("mark"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, holdOpen(t, from))
	to := filepath.Join(filepath.Dir(from), "attempt.json")
	if err := renameDurably(from, to); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(to); err != nil || string(got) != "mark" || exists(from) {
		t.Errorf("moved %q, %v; the old name is there: %v", got, err, exists(from))
	}
	if err := renameDurably(from, to); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("renameDurably without a file = %v", err)
	}
}

func TestRenameGivesUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "widget.exe")
	if err := os.WriteFile(path, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	release := holdOpen(t, path)
	defer release()
	start := time.Now()
	if err := rename(path, path+".old"); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		!strings.Contains(err.Error(), "stayed in use") {
		t.Errorf("rename = %v, want the sharing violation", err)
	}
	if took := time.Since(start); took < renamePatience || took > 2*renamePatience {
		t.Errorf("gave up after %s, want about %s", took, renamePatience)
	}
}
