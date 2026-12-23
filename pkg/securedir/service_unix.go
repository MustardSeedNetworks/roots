// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package securedir

import (
	"fmt"
	"os"
	"syscall"
)

func ownFilesAsAdministrators() error { return nil }

func enableBackupPrivileges() error { return nil }

func openForBackup(dir *os.Root, name string) (*os.File, error) {
	return dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

func createKey(dir *os.Root, name string, _ trustSet) (*os.File, error) {
	return dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

func handToDirOwner(dir *os.Root, name string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	dirInfo, err := dir.Stat(".")
	if err != nil {
		return fmt.Errorf("securedir: %w", err)
	}
	if info, statErr := dir.Lstat(name); statErr != nil || !info.Mode().IsRegular() {
		return statErr
	}
	// Judged and changed through one handle, so nothing can be swapped between.
	file, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("securedir: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("securedir: %w", err)
	}
	owner, dirOK := dirInfo.Sys().(*syscall.Stat_t)
	current, fileOK := info.Sys().(*syscall.Stat_t)
	if !dirOK || !fileOK || owner.Uid == 0 ||
		current.Uid != 0 || current.Nlink != 1 || !info.Mode().IsRegular() {
		return nil
	}
	if err = file.Chown(int(owner.Uid), int(owner.Gid)); err != nil {
		return fmt.Errorf("securedir: give %s to the owner of its directory: %w", name, err)
	}
	return nil
}
