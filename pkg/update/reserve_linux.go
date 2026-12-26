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
