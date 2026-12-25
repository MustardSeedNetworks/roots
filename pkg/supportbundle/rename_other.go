// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package supportbundle

import (
	"errors"
	"fmt"
	"os"
)

func rename(dir *os.Root, from, to string) error { return dir.Rename(from, to) }

// syncDir puts the names in a directory on the disk.
func syncDir(dir *os.Root, name string) error {
	opened, err := dir.Open(name)
	if err != nil {
		return fmt.Errorf("supportbundle: flush a directory: %w", err)
	}
	if err = errors.Join(opened.Sync(), opened.Close()); err != nil {
		return fmt.Errorf("supportbundle: flush a directory: %w", err)
	}
	return nil
}

// recordWriter is the account that wrote a record.
func recordWriter(file *os.File) (owner, error) {
	info, err := file.Stat()
	if err != nil {
		return owner{}, err
	}
	uid, gid, known := ownerOf(info)
	return owner{uid: uid, gid: gid, known: known}, nil
}
