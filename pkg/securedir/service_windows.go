// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

func handToDirOwner(*os.Root, string) error { return nil }

func ownFilesAsAdministrators() error {
	if !canOwnAsAdministrators() {
		return nil
	}
	administrators, err := windows.StringToSid(sidAdministrators)
	if err != nil {
		return fmt.Errorf("securedir: resolve the Administrators group: %w", err)
	}
	return setDefaultOwner(administrators)
}

// setDefaultOwner sets the owner Windows gives the files this process creates.
func setDefaultOwner(owner *windows.SID) error {
	var token windows.Token
	err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_ADJUST_DEFAULT, &token)
	if err != nil {
		return fmt.Errorf("securedir: open the process token: %w", err)
	}
	defer token.Close()
	info := struct{ Owner *windows.SID }{owner} // TOKEN_OWNER
	err = windows.SetTokenInformation(token, windows.TokenOwner,
		(*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		return fmt.Errorf("securedir: set the owner of new files: %w", err)
	}
	return nil
}

// privilegeNumbers has the numbers that this computer gives privileges, by name. They stay
// the same until it restarts, and a program that copies files needs two for every one.
var privilegeNumbers sync.Map

func privilegeNumber(name string) (windows.LUID, error) {
	if known, ok := privilegeNumbers.Load(name); ok {
		return known.(windows.LUID), nil
	}
	var number windows.LUID
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return number, err
	}
	if err = windows.LookupPrivilegeValue(nil, wide, &number); err != nil {
		return number, fmt.Errorf("securedir: look up %s: %w", name, err)
	}
	privilegeNumbers.Store(name, number)
	return number, nil
}

func enableBackupPrivileges() error {
	var token windows.Token
	err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token)
	if err != nil {
		return fmt.Errorf("securedir: open the process token: %w", err)
	}
	defer token.Close()
	for _, name := range []string{"SeBackupPrivilege", "SeRestorePrivilege"} {
		number, numberErr := privilegeNumber(name)
		if numberErr != nil {
			return numberErr
		}
		privileges := windows.Tokenprivileges{PrivilegeCount: 1}
		privileges.Privileges[0] = windows.LUIDAndAttributes{Luid: number, Attributes: windows.SE_PRIVILEGE_ENABLED}
		if err = windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil); err != nil {
			return fmt.Errorf("securedir: enable %s: %w", name, err)
		}
	}
	return nil
}

func openForBackup(dir *os.Root, name string) (*os.File, error) {
	return dir.OpenFile(name, os.O_RDONLY|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}

func createKey(dir *os.Root, name string, trust trustSet) (*os.File, error) {
	name = filepath.ToSlash(name)
	base := path.Base(name)
	if err := plainName(base); err != nil {
		return nil, err
	}
	// An elevated administrator names the owner, because a key their own
	// account owns is refused.
	sd, err := windows.SecurityDescriptorFromString(trust.sddl(false, canOwnAsAdministrators()))
	if err != nil {
		return nil, fmt.Errorf("securedir: build security descriptor: %w", err)
	}
	parent, err := dir.Open(path.Dir(name))
	if err != nil {
		return nil, fmt.Errorf("securedir: %w", err)
	}
	defer parent.Close()
	handle, err := ntOpen(windows.Handle(parent.Fd()), base, newFileAccess,
		shareNoDelete, windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE, sd)
	if err != nil {
		return nil, fmt.Errorf("securedir: %w", &os.PathError{Op: "create", Path: name, Err: err})
	}
	return os.NewFile(uintptr(handle), name), nil
}
