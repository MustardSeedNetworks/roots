// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update

import (
	"os"
	"syscall"
)

// lockHolder reports whether another process holds an fcntl lock on path, and which. It is 0
// for one that cannot be seen from here. This process has no such lock on path, which the
// close would let go of.
func lockHolder(path string) (pid int, held bool) {
	file, err := os.OpenFile(path, os.O_RDONLY|openNoWait, 0)
	if err != nil {
		return 0, false
	}
	defer file.Close()
	lock := syscall.Flock_t{Type: syscall.F_WRLCK}
	if err = syscall.FcntlFlock(file.Fd(), syscall.F_GETLK, &lock); err != nil {
		return 0, false
	}
	return int(lock.Pid), lock.Type != syscall.F_UNLCK
}
