// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func allocate(file *os.File, size int64) error {
	for {
		if err := unix.Fallocate(int(file.Fd()), 0, 0, size); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

// writeOutDeleted has the file system of dir count what was deleted a moment ago as
// free. btrfs does that only with its next transaction, up to half a minute later.
func writeOutDeleted(dir string) error {
	folder, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer folder.Close()
	return os.NewSyscallError("syncfs", unix.Syncfs(int(folder.Fd())))
}
