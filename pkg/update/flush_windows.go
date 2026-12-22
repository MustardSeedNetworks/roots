// SPDX-License-Identifier: BUSL-1.1

package update

import "os"

// flushInstalled does nothing: Windows Installer writes its files through, and
// replaceBinary flushes the one it writes.
func flushInstalled() error { return nil }

// syncDir does nothing: Windows cannot flush a directory, and NTFS journals
// the names itself.
func syncDir(*os.Root, string) error { return nil }
