// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// openNonblock is nothing on Windows, which has no pipes in directories.
const openNonblock = 0

// ShareWithDataDir does nothing on Windows: the lock file inherits the data
// directory's ACL.
func ShareWithDataDir(string, string) error { return nil }

// shareInDataDir does nothing on Windows: a new file inherits the data
// directory's ACL.
func shareInDataDir(*os.Root, string) error { return nil }

// makeStateDir creates dst for a copy of src with src's own access control from
// the start. Under a parent such as %ProgramData% an inherited one would let
// other users into the copy.
func makeStateDir(src *os.Root, dst string, _ fs.FileMode) error {
	owner, dacl, _, err := accessControl(src, ".")
	if err != nil {
		return err
	}
	sd, err := windows.NewSecurityDescriptor()
	if err == nil {
		err = sd.SetOwner(owner, false)
	}
	if err == nil {
		err = sd.SetDACL(dacl, true, false)
	}
	if err == nil {
		err = sd.SetControl(windows.SE_DACL_PROTECTED, windows.SE_DACL_PROTECTED)
	}
	if err != nil {
		return fmt.Errorf("build the access control of %s: %w", dst, err)
	}
	attributes := &windows.SecurityAttributes{SecurityDescriptor: sd}
	attributes.Length = uint32(unsafe.Sizeof(*attributes))
	name, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	if err = windows.CreateDirectory(name, attributes); err != nil {
		return &os.PathError{Op: "mkdir", Path: dst, Err: err}
	}
	return nil
}

// accessControl reads the owner and DACL of name under root, and whether the
// DACL is protected: the entry's own rather than its directory's.
func accessControl(root *os.Root, name string) (owner *windows.SID, dacl *windows.ACL, protected bool, err error) {
	file, err := securedir.OpenForBackup(root, name)
	if err != nil {
		return nil, nil, false, err
	}
	defer file.Close()
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil, nil, false, fmt.Errorf("read the access control of %s: %w", name, err)
	}
	control, _, controlErr := sd.Control()
	owner, _, ownerErr := sd.Owner()
	dacl, _, daclErr := sd.DACL()
	if err = errors.Join(controlErr, ownerErr, daclErr); err != nil {
		return nil, nil, false, fmt.Errorf("read the access control of %s: %w", name, err)
	}
	return owner, dacl, control&windows.SE_DACL_PROTECTED != 0, nil
}

// copyAccess gives the copy of a file or directory the original's own access
// control. Only a protected descriptor is the entry's own, as on a key kept
// from Administrators; anything else inherits, and so does its copy, from a
// parent that has the original parent's. dst is inside the verb's private
// directory, or has the data directory's own access control, so its path is
// safe to use.
func copyAccess(src, dst *os.Root, name string, info fs.FileInfo) error {
	if info.Mode()&fs.ModeSymlink != 0 || name == "." {
		return nil
	}
	owner, dacl, protected, err := accessControl(src, name)
	if err != nil || !protected {
		return err
	}
	err = windows.SetNamedSecurityInfo(filepath.Join(dst.Name(), name), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil)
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

// checkOpenedPrivateDir refuses dir unless it, and everything in it, is owned and
// writable by trusted principals only. It goes by the path: only
// administrators can replace a directory that securedir made.
func checkOpenedPrivateDir(_ *os.Root, dir string, trust securedir.Options) error {
	parent, err := securedir.Canonical(filepath.Dir(dir), trust)
	if err == nil {
		err = securedir.Verify(filepath.Join(parent, filepath.Base(dir)), trust)
	}
	if err != nil {
		return fmt.Errorf("%s is not a directory only administrators can use: %w", dir, err)
	}
	return nil
}

// checkOwnFile has nothing to add: checkOpenedPrivateDir judged the files too.
func checkOwnFile(fs.FileInfo, int) error { return nil }

// ownDir reports a directory only administrators can use. Anyone may be able to
// make one beside the data.
func ownDir(root *os.Root, dir string, trust securedir.Options) bool {
	return checkOpenedPrivateDir(root, dir, trust) == nil
}
