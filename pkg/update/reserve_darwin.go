// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"

	"golang.org/x/sys/unix"
)

func allocate(file *os.File, size int64) error {
	if err := unix.FcntlFstore(file.Fd(), unix.F_PREALLOCATE, &unix.Fstore_t{
		Flags: unix.F_ALLOCATEALL, Posmode: unix.F_PEOFPOSMODE, Length: size,
	}); err != nil {
		return err
	}
	// What lies beyond the end of a file goes when it is closed.
	return file.Truncate(size)
}

// writeOutDeleted has nothing to do: APFS counts a deleted file as free at once.
func writeOutDeleted(string) error { return nil }
