// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// TestMeasureRenames prints which way to open a file keeps which rename from replacing it.
func TestMeasureRenames(t *testing.T) {
	opts := userOpts(t)
	readers := map[string]func(dir, name string) (*os.File, error){
		"nobody":  func(string, string) (*os.File, error) { return nil, nil },
		"os.Open": func(dir, name string) (*os.File, error) { return os.Open(filepath.Join(dir, name)) },
		"os.Root": func(dir, name string) (*os.File, error) {
			root, err := os.OpenRoot(dir)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			return root.Open(name)
		},
		"securedir.OpenFile": func(dir, name string) (*os.File, error) {
			return OpenFile(filepath.Join(dir, name), os.O_RDONLY, opts)
		},
	}
	byHandle := func(rename func(file, dir windows.Handle, name string) error) func(dir, from, to string) error {
		return func(dir, from, to string) error {
			c, err := pinDir(dir, trustOf(t, opts))
			if err != nil {
				return err
			}
			defer c.close()
			file, err := ntOpen(c.leaf.handle, from, windows.GENERIC_WRITE|windows.DELETE, 0, windows.FILE_OPEN,
				windows.FILE_NON_DIRECTORY_FILE, nil)
			if err != nil {
				return err
			}
			defer func() { _ = windows.CloseHandle(file) }()
			return rename(file, c.leaf.handle, to)
		}
	}
	renames := map[string]func(dir, from, to string) error{
		"os.Rename": func(dir, from, to string) error {
			return os.Rename(filepath.Join(dir, from), filepath.Join(dir, to))
		},
		"Root.Rename": func(dir, from, to string) error {
			root, err := os.OpenRoot(dir)
			if err != nil {
				return err
			}
			defer root.Close()
			return root.Rename(from, to)
		},
		"securedir": byHandle(renameInto),
	}
	for how, open := range readers {
		for which, rename := range renames {
			dir := filepath.Join(t.TempDir(), "data")
			if err := Ensure(dir, opts); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"old", "new"} {
				if err := WriteFile(filepath.Join(dir, name), []byte(name), opts); err != nil {
					t.Fatal(err)
				}
			}
			reader, err := open(dir, "old")
			if err != nil {
				t.Errorf("open with %s: %v", how, err)
				continue
			}
			err = rename(dir, "new", "old")
			if reader != nil {
				_ = reader.Close()
			}
			got, readErr := os.ReadFile(filepath.Join(dir, "old"))
			t.Logf("MEASURED | %s | %s | %v | %s %v", how, which, err, got, readErr)
		}
	}
}

func trustOf(t *testing.T, opts Options) trustSet {
	t.Helper()
	trust, err := newTrustSet(opts)
	if err != nil {
		t.Fatal(err)
	}
	return trust
}
