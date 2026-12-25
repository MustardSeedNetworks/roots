// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const (
	renamePatience = 5 * time.Second
	renamePause    = 50 * time.Millisecond
)

// rename is [os.Rename] for a host where something else opens a new file for a
// moment, as a virus scanner does. Windows refuses the rename for as long as
// that lasts: with a sharing violation for a file, and with access denied for a
// directory that holds one. An update must not fail for that, nor its undoing.
func rename(from, to string) error { return retryRename(from, to, os.Rename) }

// renameDurably is rename, and on the disk when it returns. syncDirs cannot do that
// on Windows, which has no way to flush a directory.
func renameDurably(from, to string) error { return retryRename(from, to, moveWriteThrough) }

func moveWriteThrough(from, to string) error {
	old, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if err = windows.MoveFileEx(old, name, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

func retryRename(from, to string, move func(from, to string) error) error {
	deadline := time.Now().Add(renamePatience)
	for {
		err := move(from, to)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s stayed in use, or closed to this account, for %s: %w", from, renamePatience, err)
		}
		time.Sleep(renamePause)
	}
}
