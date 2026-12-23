// SPDX-License-Identifier: BUSL-1.1

package opendir

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
	if _, err = Open(filepath.Join(base, "dir", "file")); !errors.Is(err, errNotDirectory) {
		t.Errorf("a file: %v", err)
	}
	if _, err = Open(filepath.Join(base, "none")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing one: %v", err)
	}
}

// Whoever can write the parent can put something else under the name once it has
// been judged. A link that stays inside the parent is one an [os.Root] follows.
func TestSwappedDirectoryIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a link needs a privilege there")
	}
	for name, swap := range map[string]func(dir string) error{
		"a link to a sibling": func(dir string) error { return os.Symlink("sibling", dir) },
		"another directory":   func(dir string) error { return os.Mkdir(dir, 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			parent, base := fixture(t)
			dir := filepath.Join(base, "dir")
			root, err := in(parent, "dir", func() {
				if err := errors.Join(os.Rename(dir, dir+".aside"), swap(dir)); err != nil {
					t.Fatal(err)
				}
			})
			if !errors.Is(err, errReplaced) || root != nil {
				t.Errorf("got %v, %v; want errReplaced", root, err)
			}
		})
	}
	t.Run("a link from the start", func(t *testing.T) {
		parent, base := fixture(t)
		if err := os.Symlink("sibling", filepath.Join(base, "link")); err != nil {
			t.Fatal(err)
		}
		if _, err := In(parent, "link"); !errors.Is(err, errNotDirectory) {
			t.Errorf("got %v, want errNotDirectory", err)
		}
	})
}
