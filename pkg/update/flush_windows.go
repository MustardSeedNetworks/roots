// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"os"
)

// flushInstalled writes out all files of changed, copies that a hook of the product worked
// on: it does not say which of them. The rest is on the disk already: Windows Installer
// writes its files through, and the updater flushes each file that it writes itself.
func (u *Updater) flushInstalled(changed ...string) error {
	for _, dir := range changed {
		if err := flushFiles(dir); err != nil {
			return err
		}
	}
	return nil
}

// syncDir does nothing: Windows cannot flush a directory. NTFS journals the names, so
// after a power cut an old name can be back, but only with a whole file. Where that is not
// enough the file is flushed under its new name, or renamed with [renameDurably].
func syncDir(*os.Root, string) error { return nil }

// Windows cannot make two directories change places in one step.
func exchangeDirs(string, string) error          { return errors.ErrUnsupported }
func swappable(*os.Root) error                   { return errors.ErrUnsupported }
func linkEntry(*os.Root, *os.Root, string) error { return errors.ErrUnsupported }
