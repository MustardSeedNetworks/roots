// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"

	"golang.org/x/sys/unix"
)

// exchangeDirs makes the directories a and b change places in one step.
func exchangeDirs(a, b string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE); err != nil {
		return err
	}
	syncParents(a, b)
	return nil
}

// swappable reports whether nothing would be lost with the data directory
// itself but its owner and mode, which its replacement has too.
func swappable(live *os.Root) error {
	dir, err := live.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	// The SELinux label follows from the place. Anything else is an access
	// rule an operator set on the directory itself.
	return onlyAttributes(dir, "security.selinux")
}
