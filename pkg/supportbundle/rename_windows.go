// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

const (
	renamePatience = 5 * time.Second
	renamePause    = 50 * time.Millisecond
)

// rename waits for a file that something else has open for a moment, as a virus
// scanner does with a new one. Windows reports that in two ways.
func rename(dir *os.Root, from, to string) error {
	for deadline := time.Now().Add(renamePatience); ; time.Sleep(renamePause) {
		err := dir.Rename(from, to)
		held := errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
		if !held || time.Now().After(deadline) {
			return err
		}
	}
}

// syncDir puts the names in a directory on the disk, as a rename that is written
// through does. [os.Root] has no such rename, and the one by path could be led
// elsewhere; this only flushes, so its path can do no harm. A file system that
// cannot flush a directory has nothing more to offer, so that counts as done.
func syncDir(dir *os.Root, name string) error {
	where, err := windows.UTF16PtrFromString(filepath.Join(dir.Name(), filepath.FromSlash(name)))
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(where, windows.FILE_WRITE_DATA,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err == nil {
		err = windows.FlushFileBuffers(handle)
		if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			err = nil
		}
		err = errors.Join(err, windows.CloseHandle(handle))
	}
	if err != nil {
		return fmt.Errorf("supportbundle: flush a directory: %w", err)
	}
	return nil
}

// checkWriter refuses a record that LocalSystem, Administrators and this
// process's own account do not own. Windows gives a file the owner that made it,
// and an account cannot name another as the owner without an administrator's
// privilege. An administrator's command leaves Administrators as the owner
// ([securedir.OwnFilesAsAdministrators]).
func checkWriter(file *os.File) error {
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("supportbundle: read the owner of the restore's record: %w", err)
	}
	sid, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("supportbundle: read the owner of the restore's record: %w", err)
	}
	if sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		return nil
	}
	self, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("supportbundle: read this process's account: %w", err)
	}
	if !sid.Equals(self.User.Sid) {
		return fmt.Errorf("%w: the restore's record belongs to %s", ErrUnsafeTarget, sid)
	}
	return nil
}

// checkReach accepts any directory. Whom a record may come from is for
// checkWriter, and the owner is all that Windows is asked.
func checkReach(*os.Root, []*os.Root) error { return nil }
