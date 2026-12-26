// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"io/fs"
	"os"

	"github.com/MustardSeedNetworks/roots/internal/flush"
)

// flushInstalled writes out the files in changed, copies that a hook of the product
// changed. The rest is on the disk already: Windows Installer writes its files through, and
// the updater flushes each file that it writes itself.
func flushInstalled(_, _ string, changed ...string) error {
	for _, dir := range changed {
		if err := flushFiles(dir); err != nil {
			return err
		}
	}
	return nil
}

func flushFiles(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		file, err := root.OpenFile(name, os.O_RDWR, 0)
		if errors.Is(err, fs.ErrPermission) {
			return nil // one that is read-only was not changed either, and its copy is flushed
		}
		if err != nil {
			return err
		}
		return errors.Join(flush.File(file), file.Close())
	})
}

// syncDir does nothing: Windows cannot flush a directory. NTFS journals the names, so
// after a power cut an old name can be back, but only with a whole file. Where that is not
// enough the file is flushed under its new name, or renamed with [renameDurably].
func syncDir(*os.Root, string) error { return nil }

// Windows cannot make two directories change places in one step.
func exchangeDirs(string, string) error          { return errors.ErrUnsupported }
func swappable(*os.Root) error                   { return errors.ErrUnsupported }
func linkEntry(*os.Root, *os.Root, string) error { return errors.ErrUnsupported }
