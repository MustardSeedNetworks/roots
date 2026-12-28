// SPDX-License-Identifier: BUSL-1.1

package opendir

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
)

// [Folder] is the one way to open a folder by its path. The parts of Windows Installer are
// left out: nothing but a file or a folder can be there.
func TestEveryFolderIsOpenedHere(t *testing.T) {
	t.Parallel()
	const top = "../.."
	seen := 0
	err := fs.WalkDir(os.DirFS(top), ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir():
			if name == "internal/opendir" || name == "internal/msihelper" || entry.Name() == "node_modules" ||
				name != "." && strings.HasPrefix(entry.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		case path.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go"):
			return nil
		}
		source, err := fs.ReadFile(os.DirFS(top), name)
		if err != nil {
			return err
		}
		seen++
		if bytes.Contains(source, []byte("os.OpenRoot(")) {
			t.Errorf("%s calls os.OpenRoot; use opendir.Folder", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 100 {
		t.Errorf("only %d files were looked at", seen)
	}
}
