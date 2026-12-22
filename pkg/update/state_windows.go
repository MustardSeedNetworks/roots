// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// ShareWithDataDir does nothing on Windows: the lock file inherits the data
// directory's ACL.
func ShareWithDataDir(string, string) error { return nil }

// shareInDataDir does nothing on Windows: a new file inherits the data
// directory's ACL.
func shareInDataDir(*os.Root, string) error { return nil }

// enableCopyPrivileges turns on the backup and restore privileges an elevated
// token holds but leaves off. The data directory may hold a key that denies
// Administrators its content (securedir's ExcludeAdministrators): the verb has
// to copy it, and give the copy its owner, when an administrator runs it.
func enableCopyPrivileges() error {
	var token windows.Token
	err := windows.OpenProcessToken(windows.CurrentProcess(),
		windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token)
	if err != nil {
		return fmt.Errorf("open the process token: %w", err)
	}
	defer token.Close()
	for _, name := range []string{"SeBackupPrivilege", "SeRestorePrivilege"} {
		wide, nameErr := windows.UTF16PtrFromString(name)
		if nameErr != nil {
			return nameErr
		}
		privileges := windows.Tokenprivileges{PrivilegeCount: 1}
		privileges.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
		if err = windows.LookupPrivilegeValue(nil, wide, &privileges.Privileges[0].Luid); err != nil {
			return fmt.Errorf("look up %s: %w", name, err)
		}
		// A token without the privilege is no error here: only a file that
		// needs it then fails, by name.
		if err = windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil); err != nil {
			return fmt.Errorf("enable %s: %w", name, err)
		}
	}
	return nil
}

// openForCopy opens name for CopyState, using the backup privilege.
func openForCopy(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}

// copyAccess gives the copy of a file or directory the original's own access
// control. Only a protected descriptor is the entry's own, as on the data
// directory and on a key kept from Administrators; anything else inherits, and
// so does its copy, from a parent that has the original parent's. The data
// directory itself always keeps what it had in force, inherited or not. dst is
// inside the verb's private directory, so its path is safe to use.
func copyAccess(src, dst *os.Root, name string, info fs.FileInfo) error {
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	file, err := openForCopy(src, name)
	if err != nil {
		return err
	}
	defer file.Close()
	const parts = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, parts)
	if err != nil {
		return fmt.Errorf("read the access control of %s: %w", name, err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	if control&windows.SE_DACL_PROTECTED == 0 && name != "." {
		return nil
	}
	owner, _, ownerErr := sd.Owner()
	dacl, _, daclErr := sd.DACL()
	if err = errors.Join(ownerErr, daclErr); err != nil {
		return fmt.Errorf("read the access control of %s: %w", name, err)
	}
	err = windows.SetNamedSecurityInfo(filepath.Join(dst.Name(), name), windows.SE_FILE_OBJECT,
		parts|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, dacl, nil)
	if err != nil {
		return fmt.Errorf("copy the access control of %s: %w", name, err)
	}
	return nil
}

// makePrivateDir creates path, which must not exist, as a [securedir] tree:
// its descriptor is set at creation and inherits nothing from a parent such as
// %ProgramData%, where any user may add entries.
func makePrivateDir(path string, trust securedir.Options) error {
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(err, fmt.Errorf("%s: %w", path, fs.ErrExist))
	}
	canonical, err := securedir.Canonical(path, trust)
	if err != nil {
		return err
	}
	return securedir.Ensure(canonical, trust)
}

// checkPrivateDir refuses dir unless it, and everything in it, is owned and
// writable by trusted principals only.
func checkPrivateDir(dir string, trust securedir.Options) error {
	if _, err := os.Lstat(dir); err != nil {
		return err
	}
	parent, err := securedir.Canonical(filepath.Dir(dir), trust)
	if err == nil {
		err = securedir.Verify(filepath.Join(parent, filepath.Base(dir)), trust)
	}
	if err != nil {
		return fmt.Errorf("%s is not a directory only administrators can use: %w", dir, err)
	}
	return nil
}
