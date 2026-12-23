// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"os"
)

// flushInstalled does nothing: Windows Installer writes its files through,
// replaceBinary flushes the one it writes and a copy each of its files, and NTFS
// journals the names.
func flushInstalled(_, _ string) error { return nil }

// syncDir does nothing: Windows cannot flush a directory, and NTFS journals
// the names itself.
func syncDir(*os.Root, string) error { return nil }

// Windows cannot make two directories change places in one step.
func exchangeDirs(string, string) error          { return errors.ErrUnsupported }
func swappable(*os.Root) error                   { return errors.ErrUnsupported }
func linkEntry(*os.Root, *os.Root, string) error { return errors.ErrUnsupported }
