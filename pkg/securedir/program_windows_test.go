// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// programDir is a folder as an installer leaves one: everybody may read and start what is
// in it, and an administrator's own account owns it all.
func programDir(t *testing.T) (dir, program string) {
	t.Helper()
	dir, state := serviceDir(t, forTheService)
	program = filepath.Join(dir, "tool.exe")
	if err := os.Rename(state, program); err != nil {
		t.Fatal(err)
	}
	user := currentUserSID(t)
	const everybodyReads = "(A;;0x1200a9;;;BU)"
	for _, name := range []string{"tool.exe", "helper.dll", "readme.txt"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		setDACL(t, path, forTheService+everybodyReads+"(A;;FA;;;"+user+")")
		setOwner(t, path, user)
	}
	// What a new file would inherit, as below Program Files: its creator's full access.
	setDACL(t, dir, forTheService+everybodyReads+"(A;;FA;;;"+user+")(A;OICIIO;GA;;;CO)")
	setOwner(t, dir, user)
	return dir, program
}

func TestVerifyProgramAcceptsWhatOnlyAdministratorsCanReplace(t *testing.T) {
	dir, program := programDir(t)
	if err := Verify(dir, Options{}); err == nil {
		t.Fatal("Verify accepts the folder too; the test shows nothing")
	}
	setDACL(t, filepath.Join(dir, "readme.txt"), forTheService+"(A;;FA;;;BU)") // never loaded
	if err := VerifyProgram(program); err != nil {
		t.Errorf("VerifyProgram: %v", err)
	}
}

func TestVerifyProgramRefusesWhatOthersCanReplace(t *testing.T) {
	const everybodyWrites = forTheService + "(A;;0x1301bf;;;BU)"
	for name, damage := range map[string]func(t *testing.T, dir string){
		"the program":  func(t *testing.T, dir string) { setDACL(t, filepath.Join(dir, "tool.exe"), everybodyWrites) },
		"a library":    func(t *testing.T, dir string) { setDACL(t, filepath.Join(dir, "helper.dll"), everybodyWrites) },
		"the folder":   func(t *testing.T, dir string) { setDACL(t, dir, everybodyWrites) },
		"a new file":   func(t *testing.T, dir string) { setDACL(t, dir, forTheService+"(A;;0x2;;;BU)") },
		"another user": func(t *testing.T, dir string) { setOwner(t, filepath.Join(dir, "tool.exe"), guestOf(t)) },
	} {
		t.Run(name, func(t *testing.T) {
			dir, program := programDir(t)
			damage(t, dir)
			err := VerifyProgram(program)
			if !errors.Is(err, ErrUnsafeAccess) && !errors.Is(err, ErrUntrustedOwner) {
				t.Errorf("VerifyProgram = %v; want it refused", err)
			}
		})
	}
}

func TestVerifyProgramRefusesARedirectedLibraryFolder(t *testing.T) {
	_, program := programDir(t)
	redirected := program + ".local"
	if err := os.Mkdir(redirected, 0o700); err != nil {
		t.Fatal(err)
	}
	setDACL(t, redirected, forTheService)
	setOwner(t, redirected, currentUserSID(t))
	if err := VerifyProgram(program); !errors.Is(err, ErrUnsafeAccess) {
		t.Errorf("VerifyProgram beside %s = %v; want it refused", redirected, err)
	}
}

// Cygwin takes the folder above the program's as its root and reads the settings in etc there.
func TestVerifyProgramChecksCygwinSettings(t *testing.T) {
	const everybodyWrites = forTheService + "(A;;0x1301bf;;;BU)"
	setup := func(t *testing.T) (root, program string) {
		t.Helper()
		root, _ = programDir(t) // not the program's own folder: the one above is ProgramData itself
		user := currentUserSID(t)
		own := func(path string) {
			setDACL(t, path, forTheService+"(A;;FA;;;"+user+")")
			setOwner(t, path, user)
		}
		own(root)
		for _, name := range []string{"bin", "etc", `etc\fstab.d`} {
			if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
				t.Fatal(err)
			}
			own(filepath.Join(root, name))
		}
		for _, name := range []string{`bin\tool.exe`, `bin\cygwin1.dll`, `etc\fstab`, `etc\fstab.d\LOCAL SERVICE`} {
			if err := os.WriteFile(filepath.Join(root, name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			own(filepath.Join(root, name))
		}
		return root, filepath.Join(root, "bin", "tool.exe")
	}
	t.Run("only administrators", func(t *testing.T) {
		_, program := setup(t)
		if err := VerifyProgram(program); err != nil {
			t.Errorf("VerifyProgram: %v", err)
		}
	})
	for _, open := range []string{".", "etc", `etc\fstab`, `etc\fstab.d`, `etc\fstab.d\LOCAL SERVICE`} {
		t.Run(open, func(t *testing.T) {
			root, program := setup(t)
			setDACL(t, filepath.Join(root, open), everybodyWrites)
			if err := VerifyProgram(program); !errors.Is(err, ErrUnsafeAccess) {
				t.Errorf("VerifyProgram = %v; want it refused", err)
			}
		})
	}
}

// setExactDACL sets the entries and control bits of sddl as they are: setDACL has Windows
// work out the inherited ones.
func setExactDACL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatalf("parse %q: %v", sddl, err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	if err = windows.SetKernelObjectSecurity(handle, windows.DACL_SECURITY_INFORMATION, sd); err != nil {
		t.Fatalf("set DACL on %s: %v", path, err)
	}
}

// winget leaves what it installs for the whole computer readable for administrators only.
func TestVerifyProgramForLetsOneAccountRead(t *testing.T) {
	const localService = "S-1-5-19"
	dir, program := programDir(t)
	user := currentUserSID(t)
	library, unrelated := filepath.Join(dir, "helper.dll"), filepath.Join(dir, "readme.txt")
	all := []string{dir, program, library, unrelated}
	entries := strings.TrimPrefix(forTheService, "D:P") + "(A;ID;FA;;;" + user + ")"
	install := func() {
		for _, path := range all {
			setExactDACL(t, path, "D:ARAI"+entries)
		}
	}
	install()
	setExactDACL(t, library, "D:PARAI"+entries)
	const marks = windows.SE_DACL_PROTECTED | windows.SE_DACL_AUTO_INHERITED
	before, control := map[string]descriptor{}, map[string]windows.SECURITY_DESCRIPTOR_CONTROL{}
	for _, path := range all {
		before[path], control[path] = readNamed(t, path)
	}
	if control[program]&marks != windows.SE_DACL_AUTO_INHERITED || control[library]&marks != marks {
		t.Fatalf("the test did not start as intended: %#x, %#x", control[program], control[library])
	}

	if changed, err := VerifyProgramFor(program, localService, false); changed || !errors.Is(err, ErrNotReadable) {
		t.Fatalf("VerifyProgramFor without allow = %t, %v; want ErrNotReadable", changed, err)
	}
	for _, again := range []bool{false, true} {
		if changed, err := VerifyProgramFor(program, localService, true); err != nil || changed == again {
			t.Fatalf("VerifyProgramFor (again: %t) = %t, %v", again, changed, err)
		}
	}
	for _, path := range all {
		after, controlAfter := readNamed(t, path)
		if controlAfter&marks != control[path]&marks {
			t.Errorf("%s: control bits %#x became %#x", path, control[path], controlAfter)
		}
		var others []ace
		added := 0
		for _, e := range after.aces {
			if e.sid != localService {
				others = append(others, e)
				continue
			}
			added++
			wantFlags := byte(0)
			if path == dir {
				wantFlags = 0x3 // files and folders inherit it
			}
			if e.typ != aceAccessAllowed || e.mask != maskRun || e.flags != wantFlags {
				t.Errorf("%s: added %+v", path, e)
			}
		}
		if after.owner != before[path].owner || !slices.Equal(others, before[path].aces) {
			t.Errorf("%s: the other entries were %+v and are %+v", path, before[path].aces, others)
		}
		if want := map[bool]int{true: 0, false: 1}[path == unrelated]; added != want {
			t.Errorf("%s: %d entries for the account; want %d", path, added, want)
		}
	}

	install() // an upgrade puts new files there
	if changed, err := VerifyProgramFor(program, localService, true); err != nil || !changed {
		t.Errorf("VerifyProgramFor after an upgrade = %t, %v", changed, err)
	}

	install() // SERVICE is a group that LocalService is in, and tool.exe comes after helper.dll
	setExactDACL(t, program, "D:ARAI"+entries+"(D;ID;0x1;;;SU)")
	if changed, err := VerifyProgramFor(program, localService, true); changed || !errors.Is(err, ErrNotReadable) {
		t.Errorf("VerifyProgramFor against an inherited refusal = %t, %v; want ErrNotReadable", changed, err)
	}
	for _, path := range all {
		if after, _ := readNamed(t, path); slices.ContainsFunc(after.aces, func(e ace) bool { return e.sid == localService }) {
			t.Errorf("%s: an entry was added against a refusal", path)
		}
	}

	install()
	setDACL(t, library, forTheService+"(A;;FA;;;BU)")
	if changed, err := VerifyProgramFor(program, localService, true); changed || !errors.Is(err, ErrUnsafeAccess) {
		t.Errorf("VerifyProgramFor of a replaceable program = %t, %v; want it refused and left alone", changed, err)
	}
}

// A file whose rights this process may not change is not one that could not be checked.
func TestVerifyProgramForNamesARefusedOpen(t *testing.T) {
	dir, program := programDir(t)
	setDACL(t, dir, forTheService+"(A;;FA;;;"+currentUserSID(t)+")")
	// The entry for OWNER RIGHTS takes away what an owner may do without any entry.
	setDACL(t, program, "D:P(A;;FA;;;SY)(A;;0x1200a9;;;BA)(A;;0x1200a9;;;S-1-3-4)")
	changed, err := VerifyProgramFor(program, "S-1-5-19", true)
	if changed || !errors.Is(err, ErrNotReadable) || !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("VerifyProgramFor = %t, %v; want ErrNotReadable for the refused open", changed, err)
	}
}

func TestVerifyProgramNeedsTheProgram(t *testing.T) {
	dir, _ := programDir(t)
	if err := VerifyProgram(filepath.Join(dir, "other.exe")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("VerifyProgram of a program that is not there = %v", err)
	}
	if err := VerifyProgram("tool.exe"); err == nil {
		t.Error("VerifyProgram accepts a relative path")
	}
}
