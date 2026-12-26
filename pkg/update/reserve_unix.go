// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// allocated is what the file system has set aside for file, not its length.
func allocated(file *os.File) (uint64, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return 0, err
	}
	return uint64(max(stat.Blocks, 0)) * 512, nil
}

func diskFull(err error) bool { return errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) }
