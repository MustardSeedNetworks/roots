// SPDX-License-Identifier: BUSL-1.1

package runas

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func ownerOf([]string) error { return nil }

func controllerOf(string) (string, error) { return "", nil }

// openFile opens the file itself, never what a link in its place leads to, and
// then asks the handle where it is: a link anywhere in the path leads elsewhere.
// Everything is judged by the handle, so nothing can change in between. A mapped
// drive and a link that Windows itself made are refused too.
func openFile(path string) (*os.File, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(full)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	// FILE_FLAG_BACKUP_SEMANTICS opens a folder, so that it is refused as one. It
	// skips access checks only for a process that enables SeBackupPrivilege, which
	// none of ours may.
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if err = checkHandle(handle, full); err != nil {
		return nil, errors.Join(fmt.Errorf("%w: %s", err, path), windows.CloseHandle(handle))
	}
	return regular(path, os.NewFile(uintptr(handle), path), anyFile)
}

func checkHandle(handle windows.Handle, full string) error {
	if kind, err := windows.GetFileType(handle); err != nil || kind != windows.FILE_TYPE_DISK {
		return errors.Join(ErrNotServiceFile, err) // a pipe or a device
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return ErrNotServiceFile
	}
	is, err := pathName(func(buf *uint16, size uint32) (uint32, error) {
		return windows.GetFinalPathNameByHandle(handle, buf, size, 0)
	})
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(full)
	if err != nil {
		return err
	}
	// The handle knows no short names (PROGRA~1), the caller may use them.
	asked, err := pathName(func(buf *uint16, size uint32) (uint32, error) {
		return windows.GetLongPathName(name, buf, size)
	})
	if err != nil {
		return err
	}
	if !strings.EqualFold(plainPath(is), plainPath(asked)) {
		return fmt.Errorf("%w (a link leads to %s; name the real path)", ErrNotServiceFile, plainPath(is))
	}
	return nil
}

// pathName calls ask with a buffer that is large enough for its answer.
func pathName(ask func(buf *uint16, size uint32) (uint32, error)) (string, error) {
	size := uint32(windows.MAX_PATH)
	for {
		buf := make([]uint16, size)
		n, err := ask(&buf[0], size)
		if err != nil {
			return "", err
		}
		if n < size {
			return windows.UTF16ToString(buf), nil
		}
		size = n + 1
	}
}

// plainPath is path without the prefix that turns off its interpretation.
func plainPath(path string) string {
	if share, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		return `\\` + share
	}
	return strings.TrimPrefix(path, `\\?\`)
}
