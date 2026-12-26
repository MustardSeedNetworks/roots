// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func allocate(file *os.File, size int64) error {
	if err := windows.SetFileInformationByHandle(windows.Handle(file.Fd()), windows.FileAllocationInfo,
		(*byte)(unsafe.Pointer(&size)), uint32(unsafe.Sizeof(size))); err != nil {
		return err
	}
	// What lies beyond the end of a file goes when it is closed.
	return file.Truncate(size)
}

// allocated is what the file system has set aside for file, not its length.
func allocated(file *os.File) (uint64, error) {
	var info struct { // FILE_STANDARD_INFO
		AllocationSize, EndOfFile int64
		NumberOfLinks             uint32
		DeletePending, Directory  bool
	}
	if err := windows.GetFileInformationByHandleEx(windows.Handle(file.Fd()), windows.FileStandardInfo,
		(*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return 0, err
	}
	return uint64(max(info.AllocationSize, 0)), nil
}

func diskFull(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL) ||
		errors.Is(err, windows.ERROR_DISK_QUOTA_EXCEEDED)
}

// writeOutDeleted has nothing to do: NTFS counts a deleted file as free at once.
func writeOutDeleted(string) error { return nil }
