// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func verifyProgram(path, sid string, allow bool) (changed bool, err error) {
	trust, err := newTrustSet(Options{})
	if err != nil {
		return false, err
	}
	trust.also = administratorsAccounts()

	c, err := openChain(filepath.Dir(path), true, allow, trust)
	if err != nil {
		return false, err
	}
	defer c.close()
	if err = trust.checkOpened(c.leaf, path); err != nil || sid == "" {
		return false, err
	}
	return trust.letRun(c.leaf, path, sid, allow)
}

// checkOpened checks the program at path, whose folder is open.
func (s trustSet) checkOpened(folder *object, path string) error {
	dir, program := filepath.Dir(path), filepath.Base(path)
	found, cygwin, redirected := false, false, false
	err := s.checkFolder(folder, dir, func(name string) bool {
		found = found || strings.EqualFold(name, program)
		cygwin = cygwin || strings.EqualFold(name, "cygwin1.dll")
		redirected = redirected || strings.EqualFold(name, program+".local")
		return loadedWith(program, name)
	})
	if err != nil {
		return err
	}
	if redirected {
		return fmt.Errorf("%w: Windows takes the libraries from %s.local", ErrUnsafeAccess, path)
	}
	if !found {
		return fmt.Errorf("securedir: %s: %w", path, os.ErrNotExist)
	}
	if cygwin {
		return s.verifyCygwinSettings(filepath.Dir(dir))
	}
	return nil
}

// letRun makes sure that the account sid may read the open folder and what Windows loads
// from it for the program at path. Without allow it only looks. It writes nothing before it
// has looked at everything.
func (s trustSet) letRun(folder *object, path, sid string, allow bool) (changed bool, err error) {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	objects, paths := []*object{folder}, []string{dir}
	defer func() {
		for _, obj := range objects[1:] {
			_ = windows.CloseHandle(obj.handle)
		}
	}()
	for _, entry := range entries {
		if !loadedWith(filepath.Base(path), entry.Name()) {
			continue
		}
		file := filepath.Join(dir, entry.Name())
		obj, openErr := s.openEntry(folder.handle, file, allow)
		if openErr != nil {
			return false, openErr
		}
		objects, paths = append(objects, obj), append(paths, file)
	}

	var missing []int
	for i, obj := range objects {
		may, refused := mayRun(obj.desc, sid)
		if refused || !may && !allow {
			return false, fmt.Errorf("%w: %s", ErrNotReadable, paths[i])
		}
		if !may {
			missing = append(missing, i)
		}
	}
	for _, i := range missing {
		if err = letRead(objects[i].handle, sid, i == 0); err != nil {
			return changed, fmt.Errorf("%w: %s: %w", ErrNotReadable, paths[i], err)
		}
		changed = true
	}
	return changed, nil
}

// openEntry opens a file of the open folder dir once more and checks it once more: it may be
// another one than a moment ago. The caller closes it.
func (s trustSet) openEntry(dir windows.Handle, path string, allow bool) (*object, error) {
	access := uint32(inspectAccess)
	if allow {
		access |= windows.WRITE_DAC
	}
	handle, err := ntCreate(dir, filepath.Base(path), access, shareNoDelete|windows.FILE_SHARE_DELETE, windows.FILE_OPEN, 0, nil)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, fmt.Errorf("%w: open %s: %w", ErrNotReadable, path, err)
	}
	if err != nil {
		return nil, fmt.Errorf("securedir: open %s: %w", path, err)
	}
	obj, err := describe(handle)
	if err != nil {
		err = fmt.Errorf("securedir: %s: %w", path, err)
	} else if obj.isLink() {
		err = fmt.Errorf("%w: %s", ErrReparsePoint, path)
	} else if checkErr := s.checkProgram(obj.desc); checkErr != nil {
		err = &entryError{path: path, err: checkErr}
	}
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	return obj, nil
}

// letRead adds an entry to an open object that lets the account sid read and start it. In a
// folder, new files inherit the entry.
//
// SetSecurityInfo would work out every inherited entry anew, from the folder above and down
// into the files. SetKernelObjectSecurity writes only what it is given.
func letRead(handle windows.Handle, sid string, folder bool) error {
	account, err := windows.StringToSid(sid)
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	defer runtime.KeepAlive(sd)
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	inheritance := uint32(windows.NO_INHERITANCE)
	if folder {
		inheritance = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: maskRun,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       inheritance,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeValue: windows.TrusteeValueFromSID(account),
		},
	}}, old)
	if err != nil {
		return err
	}
	added, err := windows.NewSecurityDescriptor()
	if err != nil {
		return err
	}
	if err = added.SetDACL(acl, true, false); err != nil {
		return err
	}
	// Windows keeps the mark that entries were inherited only if it is asked to.
	const inherited = windows.SE_DACL_AUTO_INHERITED | windows.SE_DACL_AUTO_INHERIT_REQ
	keep := control & (windows.SE_DACL_PROTECTED | windows.SE_DACL_AUTO_INHERITED)
	if keep&windows.SE_DACL_AUTO_INHERITED != 0 {
		keep |= windows.SE_DACL_AUTO_INHERIT_REQ
	}
	if err = added.SetControl(windows.SE_DACL_PROTECTED|inherited, keep); err != nil {
		return err
	}
	return windows.SetKernelObjectSecurity(handle, windows.DACL_SECURITY_INFORMATION, added)
}

// verifyCygwinSettings checks what a Cygwin program reads when it starts. Cygwin takes the
// folder above the one with cygwin1.dll as its root, whatever the two are called, and
// reads etc\fstab, etc\fstab.d and etc\nsswitch.conf there, among others. They decide which
// folder a path of the program means.
func (s trustSet) verifyCygwinSettings(root string) error {
	c, err := openChain(root, true, false, s)
	if err != nil {
		return err
	}
	defer c.close()
	if err = s.checkProgram(c.leaf.desc); err != nil { // who could create etc
		return &entryError{path: root, err: err}
	}
	for _, dir := range []string{filepath.Join(root, "etc"), filepath.Join(root, "etc", "fstab.d")} {
		settings, openErr := openChain(dir, true, false, s)
		if errors.Is(openErr, os.ErrNotExist) {
			return nil
		}
		if openErr != nil {
			return openErr
		}
		err = s.checkFolder(settings.leaf, dir, func(string) bool { return true })
		settings.close()
		if err != nil {
			return err
		}
	}
	return nil
}

// checkFolder checks the open folder dir and each entry in it that counts.
func (s trustSet) checkFolder(folder *object, dir string, counts func(name string) bool) error {
	if err := s.checkProgram(folder.desc); err != nil {
		return &entryError{path: dir, err: err}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !counts(entry.Name()) {
			continue
		}
		if err = s.checkEntry(folder.handle, filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (s trustSet) checkEntry(dir windows.Handle, path string) error {
	handle, err := ntInspect(dir, filepath.Base(path), shareNoDelete|windows.FILE_SHARE_DELETE, 0)
	if err != nil {
		return fmt.Errorf("securedir: open %s: %w", path, err)
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	obj, err := describe(handle)
	if err != nil {
		return fmt.Errorf("securedir: %s: %w", path, err)
	}
	if obj.isLink() {
		return fmt.Errorf("%w: %s", ErrReparsePoint, path)
	}
	if err = s.checkProgram(obj.desc); err != nil {
		return &entryError{path: path, err: err}
	}
	return nil
}

// administratorsAccounts tells whether an account is an administrator of this computer,
// and asks once for each. A domain can be slow to answer: the questions together get
// administratorsWait, and no answer in time counts as no.
func administratorsAccounts() func(sid string) bool {
	known := map[string]bool{}
	deadline := time.Now().Add(administratorsWait)
	return func(sid string) bool {
		if yes, ok := known[sid]; ok {
			return yes
		}
		answer := make(chan bool, 1)
		go func() { answer <- checkAdministrator(sid) == nil }()
		select {
		case known[sid] = <-answer:
		case <-time.After(time.Until(deadline)):
			known[sid] = false
		}
		return known[sid]
	}
}
