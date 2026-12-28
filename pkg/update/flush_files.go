// SPDX-License-Identifier: BUSL-1.1

//go:build !linux

package update

import (
	"errors"
	"io/fs"
	"os"
	"runtime"

	"github.com/MustardSeedNetworks/roots/internal/flush"
	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

// flushFiles writes out what is in dir, file by file, and on macOS the names too. A dir
// that is not there has nothing to write out.
func flushFiles(dir string) error {
	root, err := opendir.Folder(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	how := os.O_RDONLY
	if runtime.GOOS == "windows" {
		how = os.O_RDWR // or it refuses the flush
	}
	return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir():
			return syncDir(root, name)
		case !entry.Type().IsRegular():
			return nil
		}
		file, err := root.OpenFile(name, how, 0)
		if runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission) {
			return nil // one that is read-only was not changed either, and its copy is flushed
		}
		if err != nil {
			return err
		}
		return errors.Join(flush.File(file), file.Close())
	})
}
