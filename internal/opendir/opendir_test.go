// SPDX-License-Identifier: BUSL-1.1

package opendir

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fixture(t *testing.T) (parent *os.Root, base string) {
	t.Helper()
	base = t.TempDir()
	for _, name := range []string{"dir", "sibling"} {
		if err := os.Mkdir(filepath.Join(base, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = parent.Close() })
	return parent, base
}

func TestOpen(t *testing.T) {
	_, base := fixture(t)
	root, err := Open(filepath.Join(base, "dir"))
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(root.WriteFile("file", nil, 0o600), root.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(filepath.Join(base, "dir", "file")); !errors.Is(err, ErrNotDirectory) {
		t.Errorf("a file: %v", err)
	}
	if _, err = Open(filepath.Join(base, "none")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing one: %v", err)
	}
}

func TestClean(t *testing.T) {
	const refused = "refused"
	paths := map[string]string{
		"": "", ".": ".", "/": "/", "/a": "/a", "/a/": "/a", "/a//": "/a", "/a/.": "/a", "/a/./": "/a",
		"./a": "a", "a/./b": "a/b", "a//b": "a/b", "/a/..b/c..": "/a/..b/c..",
		"..": refused, "../a": refused, "/a/../b": refused, "/a/..": refused, "/a/../": refused,
	}
	if runtime.GOOS == "windows" {
		for path, want := range map[string]string{
			`C:\`: `C:\`, `C:/`: `C:\`, `C:\a\`: `C:\a`, `C:/a/.`: `C:\a`, `C:\a\.\`: `C:\a`,
			`\\server\share\`: `\\server\share\`, `\\server\share\a\`: `\\server\share\a`, `\\server\share\a/.`: `\\server\share\a`,
			`C:\a\..\b`: refused, `C:..\a`: refused, `C:/a/../b`: refused, `\\server\share\..\a`: refused,
		} {
			paths[path] = want
		}
	}
	for path, want := range paths {
		got, err := Clean(path)
		if err != nil {
			got = refused
		}
		if got != filepath.FromSlash(want) {
			t.Errorf("Clean(%q) = %q, %v; want %q", path, got, err, want)
		}
	}
}

func TestOpenAtTheTop(t *testing.T) {
	top, below := string(filepath.Separator), "usr"
	if runtime.GOOS == "windows" {
		top, below = filepath.VolumeName(os.Getenv("SystemRoot"))+top, filepath.Base(os.Getenv("SystemRoot"))
	}
	if root, err := Open(top); err == nil {
		t.Error("the top itself was opened", root.Close())
	}
	root, err := Open(filepath.Join(top, below))
	if err != nil {
		t.Fatal(err)
	}
	if err = root.Close(); err != nil {
		t.Error(err)
	}
}

func TestFolder(t *testing.T) {
	_, base := fixture(t)
	if err := os.WriteFile(filepath.Join(base, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "file", "none"} {
		if path != "" {
			path = filepath.Join(base, path)
		}
		if root, err := Folder(path); err == nil {
			t.Errorf("%q was opened: %v", path, root.Close())
		}
	}
	opens := func(path string) {
		root, err := Folder(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(root.WriteFile("seen", nil, 0o600), root.Close()); err != nil {
			t.Fatal(err)
		}
		if _, err = os.Lstat(filepath.Join(base, "sibling", "seen")); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	opens(filepath.Join(base, "sibling"))
	needsLinks(t)
	if err := errors.Join(os.Remove(filepath.Join(base, "sibling", "seen")),
		os.Symlink("sibling", filepath.Join(base, "link"))); err != nil {
		t.Fatal(err)
	}
	opens(filepath.Join(base, "link"))
}

func needsLinks(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("creating a link needs a privilege there")
	}
}

// Whoever can write the parent can put something else under the name once it has
// been judged. A link that stays inside the parent is one an [os.Root] follows.
func TestSwappedDirectoryIsRefused(t *testing.T) {
	cases := map[string]struct {
		link bool
		swap func(dir string) error
		want error
	}{
		"a link to a sibling": {link: true, swap: func(dir string) error { return os.Symlink("sibling", dir) }, want: errReplaced},
		"another directory":   {swap: func(dir string) error { return os.Mkdir(dir, 0o700) }, want: errReplaced},
		"a file":              {swap: func(dir string) error { return os.WriteFile(dir, nil, 0o600) }},
		"nothing":             {swap: func(string) error { return nil }, want: os.ErrNotExist},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if tc.link {
				needsLinks(t)
			}
			parent, base := fixture(t)
			dir := filepath.Join(base, "dir")
			root, err := in(parent, "dir", func() {
				if err := errors.Join(os.Rename(dir, dir+".aside"), tc.swap(dir)); err != nil {
					t.Fatal(err)
				}
			})
			if err == nil || root != nil {
				t.Fatalf("got %v, %v; want it refused", root, err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
			if !strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), dir+"/.") {
				t.Errorf("%q does not name %s as it is", err, dir)
			}
		})
	}
	t.Run("a link from the start", func(t *testing.T) {
		needsLinks(t)
		parent, base := fixture(t)
		if err := os.Symlink("sibling", filepath.Join(base, "link")); err != nil {
			t.Fatal(err)
		}
		if _, err := In(parent, "link"); !errors.Is(err, ErrNotDirectory) {
			t.Errorf("got %v, want ErrNotDirectory", err)
		}
	})
}
