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
	"sync"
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
	folder := filepath.Join(dir, "folder")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{existing, link, folder} {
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

func TestCreateNextFile(t *testing.T) {
	const ext = ".tar.gz"
	for name, tt := range map[string]struct {
		taken []string
		want  string
	}{
		"free":                      {want: "backup.tar.gz"},
		"taken":                     {taken: []string{"backup.tar.gz"}, want: "backup-2.tar.gz"},
		"taken twice":               {taken: []string{"backup.tar.gz", "backup-2.tar.gz"}, want: "backup-3.tar.gz"},
		"a gap":                     {taken: []string{"backup.tar.gz", "backup-3.tar.gz"}, want: "backup-2.tar.gz"},
		"only the second one taken": {taken: []string{"backup-2.tar.gz"}, want: "backup.tar.gz"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, taken := range tt.taken {
				if err := os.WriteFile(filepath.Join(dir, taken), []byte("kept"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			file, path, err := securedir.CreateNextFile(filepath.Join(dir, "backup"), ext, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err = file.Close(); err != nil {
				t.Fatal(err)
			}
			if path != filepath.Join(dir, tt.want) {
				t.Errorf("path = %s, want %s", path, tt.want)
			}
			if _, err = os.Stat(path); err != nil {
				t.Error(err)
			}
			for _, taken := range tt.taken {
				if got, err := os.ReadFile(filepath.Join(dir, taken)); err != nil || string(got) != "kept" {
					t.Errorf("%s = %q, %v; want it as it was", taken, got, err)
				}
			}
		})
	}
}

// What is in the way may be a link or a directory, and neither is touched.
func TestCreateNextFilePassesOverALinkAndADirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Symlink("target", "backup.log"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("backup-2.log", 0o700); err != nil {
		t.Fatal(err)
	}
	file, path, err := securedir.CreateNextFile("backup", ".log", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if path != "backup-3.log" {
		t.Errorf("path = %s, want backup-3.log", path)
	}
	assertOnly(t, ".", "backup-2.log", "backup-3.log", "backup.log")
}

// Two at once never get the same file.
func TestCreateNextFileAtTheSameTime(t *testing.T) {
	stem := filepath.Join(t.TempDir(), "backup")
	const count = 16
	paths := make([]string, count)
	var done sync.WaitGroup
	for i := range paths {
		done.Go(func() {
			file, path, err := securedir.CreateNextFile(stem, ".log", nil)
			if err != nil {
				t.Error(err)
				return
			}
			paths[i] = path
			_ = file.Close()
		})
	}
	done.Wait()
	slices.Sort(paths)
	if got := len(slices.Compact(paths)); got != count {
		t.Errorf("%d different files, want %d", got, count)
	}
}

func TestCreateNextFileFailsWhereNothingCanBeCreated(t *testing.T) {
	stem := filepath.Join(t.TempDir(), "missing", "backup")
	if _, _, err := securedir.CreateNextFile(stem, ".log", nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("CreateNextFile = %v, want ErrNotExist", err)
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
	if err := securedir.ReplaceFile("dir", nil, put("new")); !errors.Is(err, securedir.ErrUnsafeAccess) {
		t.Errorf("ReplaceFile on a directory = %v, want ErrUnsafeAccess", err)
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
