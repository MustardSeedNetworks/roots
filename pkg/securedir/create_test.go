// SPDX-License-Identifier: BUSL-1.1

package securedir_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

func TestCreateFileWritesANewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.tar.gz")
	file, err := securedir.CreateFile(path, nil)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	if _, err = file.WriteString("archive"); err != nil {
		t.Fatal(err)
	}
	if info, statErr := file.Stat(); statErr != nil || info.Size() != int64(len("archive")) {
		t.Fatalf("Stat of the open file = %v, %v", info, statErr)
	}
	if err = file.Chmod(0o600); err != nil {
		t.Fatalf("Chmod of the open file: %v", err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if got, readErr := fs.ReadFile(os.DirFS(filepath.Dir(path)), "backup.tar.gz"); readErr != nil || string(got) != "archive" {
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
	file, err := securedir.CreateFile("backup.tar.gz", nil)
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
		if file, err := securedir.CreateFile(path, nil); !errors.Is(err, fs.ErrExist) {
			t.Errorf("CreateFile(%s) = %v, %v; want ErrExist", filepath.Base(path), file, err)
		}
	}
	if got, err := fs.ReadFile(os.DirFS(dir), "existing"); err != nil || string(got) != "kept" {
		t.Errorf("existing file = %q, %v", got, err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the link was followed: %v", err)
	}
	if _, err := securedir.CreateFile(filepath.Join(dir, "missing", "f"), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("CreateFile in a missing directory = %v, want ErrNotExist", err)
	}
}

func put(content string) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := io.WriteString(w, content)
		return err
	}
}

const readableByAll fs.FileMode = 0o644

func TestReplaceFile(t *testing.T) {
	for name, existing := range map[string]string{"new": "", "replaced": "old contents, longer than the new"} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			root, err := os.OpenRoot(".")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			if existing != "" {
				if err = os.WriteFile("map.json", []byte(existing), 0o600); err != nil {
					t.Fatal(err)
				}
				if err = root.Chmod("map.json", readableByAll); err != nil {
					t.Fatal(err)
				}
			}
			if err = securedir.ReplaceFile("map.json", nil, put("new")); err != nil {
				t.Fatalf("ReplaceFile: %v", err)
			}
			if got, readErr := os.ReadFile("map.json"); readErr != nil || string(got) != "new" {
				t.Errorf("read back %q, %v", got, readErr)
			}
			info, err := os.Stat("map.json")
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
				t.Errorf("mode = %o, want 600", perm)
			}
			assertOnly(t, ".", "map.json")
		})
	}
}

func TestReplaceFileKeepsTheOldFileWhenWritingFails(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("map.json", []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	full := errors.New("disk full")
	err := securedir.ReplaceFile("map.json", nil, func(w io.Writer) error {
		return errors.Join(put("half")(w), full)
	})
	if !errors.Is(err, full) {
		t.Errorf("ReplaceFile = %v, want the writer's error", err)
	}
	if got, readErr := os.ReadFile("map.json"); readErr != nil || string(got) != "old" {
		t.Errorf("old file = %q, %v", got, readErr)
	}
	assertOnly(t, ".", "map.json")
}

func TestReplaceFileReplacesOnlyARegularFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("target", []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", "link"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("dir", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := securedir.ReplaceFile("link", nil, put("new")); !errors.Is(err, securedir.ErrReparsePoint) {
		t.Errorf("ReplaceFile on a link = %v, want ErrReparsePoint", err)
	}
	if err := securedir.ReplaceFile("dir", nil, put("new")); err == nil {
		t.Error("ReplaceFile replaced a directory")
	}
	if got, err := os.ReadFile("target"); err != nil || string(got) != "kept" {
		t.Errorf("the link's target = %q, %v", got, err)
	}
	assertOnly(t, ".", "dir", "link", "target")
}

func assertOnly(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(entries))
	for i, entry := range entries {
		got[i] = entry.Name()
	}
	if !slices.Equal(got, want) {
		t.Errorf("directory holds %v, want %v", got, want)
	}
}
