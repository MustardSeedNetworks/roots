// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// afterJudge, when set by a test, runs between the last check and the first
// change.
var afterJudge func()

func restoreAccess(dir string, names []string, trust trustSet) (restored []string, err error) {
	c, err := pinDir(dir, trust)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer c.close()
	options := uint32(windows.FILE_NON_DIRECTORY_FILE)
	if trust.noAdmin {
		// The file denies an administrator its content, and is to belong to SYSTEM.
		if err = enableBackupPrivileges(); err != nil {
			return nil, err
		}
		options |= windows.FILE_OPEN_FOR_BACKUP_INTENT
	}

	type file struct {
		name string
		*object
	}
	var open []file
	defer func() {
		for _, f := range open {
			f.close()
		}
	}()
	for _, name := range names {
		if slices.ContainsFunc(open, func(f file) bool { return strings.EqualFold(f.name, name) }) {
			continue
		}
		path := filepath.Join(dir, name)
		// Without FILE_SHARE_DELETE, so the name stays this file's until the end.
		// Windows keeps to that only for a handle that can also reach the data.
		handle, openErr := ntOpen(c.leaf.handle, name, inspectAccess|windows.FILE_READ_DATA|windows.WRITE_DAC|windows.WRITE_OWNER,
			shareNoDelete, windows.FILE_OPEN, options, nil)
		if errors.Is(openErr, fs.ErrNotExist) {
			continue
		}
		if openErr != nil {
			return nil, notAFile(c.leaf.handle, name, path, openErr)
		}
		obj, describeErr := describe(handle)
		if describeErr != nil {
			_ = windows.CloseHandle(handle)
			return nil, fmt.Errorf("securedir: %s: %w", path, describeErr)
		}
		wrong, judgeErr := needsRestoring(path, obj, false, trust)
		if judgeErr != nil || !wrong {
			obj.close()
			if judgeErr != nil {
				return nil, judgeErr
			}
			continue
		}
		open = append(open, file{name, obj})
	}
	if afterJudge != nil {
		afterJudge()
	}
	for _, f := range open {
		if err = trust.restore(f.handle, false); err != nil {
			return restored, fmt.Errorf("securedir: restore the access of %s: %w", filepath.Join(dir, f.name), err)
		}
		restored = append(restored, f.name)
	}
	return restored, nil
}

func restoreDirAccess(dir string, trust trustSet) (bool, error) {
	c, err := openChain(filepath.Dir(dir), true, false, trust)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer c.close()
	if err = trust.checkParent(c.leaf.desc); err != nil {
		return false, fmt.Errorf("ancestor %s: %w", filepath.Dir(dir), err)
	}
	handle, err := ntOpen(c.leaf.handle, filepath.Base(dir), dirAccess|windows.WRITE_DAC|windows.WRITE_OWNER,
		shareNoDelete, windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE, nil)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("securedir: open %s: %w", dir, err)
	}
	obj, err := describe(handle)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return false, fmt.Errorf("securedir: %s: %w", dir, err)
	}
	defer obj.close()
	wrong, err := needsRestoring(dir, obj, true, trust)
	if err != nil || !wrong {
		return false, err
	}
	if err = trust.restore(handle, true); err != nil {
		return false, fmt.Errorf("securedir: restore the access of %s: %w", dir, err)
	}
	return true, nil
}

// needsRestoring reports whether checkOne refuses the file or directory only for
// giving administrators of this computer access of their own.
func needsRestoring(path string, obj *object, dir bool, trust trustSet) (bool, error) {
	refusal := checkOne(path, obj, dir, trust)
	if refusal == nil {
		return false, nil
	}
	if err := unlessAdministrators(refusal, obj, trust); err != nil {
		return false, err
	}
	return true, nil
}

// unlessAdministrators returns nil when obj is refused only for giving
// administrators of this computer access of their own, and why not otherwise.
func unlessAdministrators(refusal error, obj *object, trust trustSet) error {
	entry, ok := errors.AsType[*entryError](refusal)
	if !ok {
		return refusal // a link, or a file with a second name
	}
	sids, unclear := trust.others(obj.desc)
	if unclear != nil {
		return refusal
	}
	return onlyAdministrators(entry, sids)
}

// administratorsWait is how long inPrivateDir's question may take.
const administratorsWait = 5 * time.Second

// inPrivateDir lets RepairAdvice ask who is behind the refusal of obj, which is in
// a private directory. No answer in time counts as somebody else.
func inPrivateDir(refusal error, obj *object, trust trustSet) error {
	entry, ok := errors.AsType[*entryError](refusal)
	if !ok {
		return refusal
	}
	judged := &object{desc: obj.desc} // the handle is closed by then
	entry.administrators = func() bool {
		answer := make(chan bool, 1)
		go func() { answer <- unlessAdministrators(refusal, judged, trust) == nil }()
		select {
		case yes := <-answer:
			return yes
		case <-time.After(administratorsWait):
			return false
		}
	}
	return refusal
}

// onlyAdministrators returns nil when sids, the accounts behind refusal, are all
// administrators of this computer. refusal names the first of them. A refusal with
// no account behind it stands.
func onlyAdministrators(refusal *entryError, sids []string) error {
	if len(sids) == 0 {
		return refusal
	}
	for i, sid := range sids {
		err := checkAdministrator(sid)
		switch {
		case err == nil:
			continue
		case i == 0:
			err = fmt.Errorf("%w; that is %w", refusal.err, err)
		default:
			err = fmt.Errorf("%w; it is also open to %w", refusal.err, err)
		}
		return &entryError{path: refusal.path, err: err}
	}
	return nil
}

// restore replaces the owner and the DACL of an open file with those of a file
// WriteFile creates, or of an open directory with those Ensure gives.
func (s trustSet) restore(handle windows.Handle, dir bool) error {
	sd, err := windows.SecurityDescriptorFromString(s.sddl(dir, false))
	if err != nil {
		return err
	}
	defer runtime.KeepAlive(sd)
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	owner := sidAdministrators
	if s.noAdmin && !dir {
		owner = sidSystem
	}
	ownerSID, err := windows.StringToSid(owner)
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		ownerSID, nil, acl, nil)
}

var procNetUserGetLocalGroups = windows.NewLazySystemDLL("netapi32.dll").NewProc("NetUserGetLocalGroups")

// checkAdministrator returns nil when sid is a user in the local Administrators
// group, directly or through a group in it. Anything else is an error that names
// sid: a group, an account that is gone, a domain that does not answer.
func checkAdministrator(sid string) error {
	user, err := windows.StringToSid(sid)
	if err != nil {
		return fmt.Errorf("%q: %w", sid, err)
	}
	account, domain, kind, err := user.LookupAccount("")
	if err != nil {
		return fmt.Errorf("%s, an account this computer does not know: %w", sid, err)
	}
	account = domain + `\` + account
	if kind != windows.SidTypeUser {
		return fmt.Errorf("%s, which is not a user account", account)
	}
	administrators, err := windows.StringToSid(sidAdministrators)
	if err != nil {
		return err
	}
	want, _, _, err := administrators.LookupAccount("")
	if err != nil {
		return fmt.Errorf("%s: look up the Administrators group: %w", account, err)
	}
	groups, err := groupsOf(account)
	if err != nil {
		return fmt.Errorf("%s, whose groups cannot be read, as when its domain does not answer: %w", account, err)
	}
	for _, group := range groups {
		if strings.EqualFold(group, want) {
			return nil
		}
	}
	return fmt.Errorf("%s, who is not an administrator of this computer", account)
}

// groupsOf is localGroups, or what a test puts in its place.
var groupsOf = localGroups

// localGroups lists the local groups account is in, directly or through another
// group.
func localGroups(account string) ([]string, error) {
	name, err := windows.UTF16PtrFromString(account)
	if err != nil {
		return nil, err
	}
	const (
		includeIndirect = 1          // LG_INCLUDE_INDIRECT
		wholeList       = 0xffffffff // MAX_PREFERRED_LENGTH
	)
	var (
		list        *byte
		read, total uint32
	)
	status, _, _ := procNetUserGetLocalGroups.Call(0, uintptr(unsafe.Pointer(name)), 0, includeIndirect,
		uintptr(unsafe.Pointer(&list)), wholeList, uintptr(unsafe.Pointer(&read)), uintptr(unsafe.Pointer(&total)))
	if list != nil {
		defer func() { _ = windows.NetApiBufferFree(list) }()
	}
	if status != 0 {
		return nil, windows.Errno(status)
	}
	groups := make([]string, 0, read)
	for _, group := range unsafe.Slice((**uint16)(unsafe.Pointer(list)), read) {
		groups = append(groups, windows.UTF16PtrToString(group))
	}
	return groups, nil
}
