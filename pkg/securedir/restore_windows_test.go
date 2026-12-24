// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// serviceDir is a directory as the installed service has it, which trusts nobody
// but SYSTEM and Administrators, with one file in it that sddl describes.
func serviceDir(t *testing.T, sddl string) (dir, file string) {
	t.Helper()
	if !canOwnAsAdministrators() {
		t.Skip("the test process is not an elevated administrator")
	}
	root, err := os.OpenRoot(os.Getenv("ProgramData"))
	if err != nil {
		t.Fatal(err)
	}
	name := "securedir-restore-" + rand.Text()
	if err = root.Mkdir(name, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.RemoveAll(name); _ = root.Close() })
	dir = filepath.Join(root.Name(), name)
	setOwner(t, dir, sidAdministrators)
	if err = Ensure(dir, Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	file = filepath.Join(dir, "state")
	if err = WriteFile(file, []byte("kept"), Options{}); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	setDACL(t, file, sddl)
	return dir, file
}

func setOwner(t *testing.T, path, sid string) {
	t.Helper()
	owner, err := windows.StringToSid(sid)
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, owner, nil, nil, nil); err != nil {
		t.Fatalf("set the owner of %s: %v", path, err)
	}
}

const forTheService = "D:P(A;;FA;;;SY)(A;;FA;;;BA)"

func TestRestoreAccessTakesAnAdministratorsAccountOff(t *testing.T) {
	user := currentUserSID(t)
	for name, owner := range map[string]string{"grantee": sidAdministrators, "owner too": user} {
		t.Run(name, func(t *testing.T) {
			dir, file := serviceDir(t, forTheService+"(A;;FA;;;"+user+")")
			setOwner(t, file, owner)
			if err := Verify(dir, Options{}); err == nil {
				t.Fatal("Verify accepts the directory as it is; the test shows nothing")
			}
			restored, err := RestoreAccess(dir, []string{"absent", "state", "State"}, Options{})
			if err != nil || !slices.Equal(restored, []string{"state"}) {
				t.Fatalf("RestoreAccess = %v, %v; want the one file", restored, err)
			}
			if err = Verify(dir, Options{}); err != nil {
				t.Errorf("Verify: %v", err)
			}
			d, control := readNamed(t, file)
			if d.owner != sidAdministrators || !slices.Equal(grantees(d), wantGrantees(sidSystem, sidAdministrators)) || control&windows.SE_DACL_PROTECTED == 0 {
				t.Errorf("the file has %+v, control %#x; want what WriteFile gives", d, control)
			}
			if got, _ := os.ReadFile(file); string(got) != "kept" {
				t.Errorf("content %q; want it as it was", got)
			}
			if restored, err = RestoreAccess(dir, []string{"state"}, Options{}); err != nil || restored != nil {
				t.Errorf("second RestoreAccess = %v, %v; want nothing to do", restored, err)
			}
		})
	}
}

// guestOf is the Guest account every Windows has, disabled and in no
// Administrators group.
func guestOf(t *testing.T) string {
	t.Helper()
	size := uint32(windows.MAX_COMPUTERNAME_LENGTH + 1)
	name := make([]uint16, size)
	if err := windows.GetComputerName(&name[0], &size); err != nil {
		t.Fatal(err)
	}
	machine, _, _, err := windows.LookupSID("", windows.UTF16ToString(name))
	if err != nil {
		t.Fatal(err)
	}
	return machine.String() + "-501"
}

func TestRestoreAccessRefusesAnybodyElse(t *testing.T) {
	admin := "(A;;FA;;;" + currentUserSID(t) + ")"
	for name, sddl := range map[string]string{
		"a user who is no administrator": forTheService + "(A;;FA;;;" + guestOf(t) + ")",
		"beside an administrator":        forTheService + admin + "(A;;FA;;;" + guestOf(t) + ")",
		"a group":                        forTheService + "(A;;FA;;;BU)",
		"an account that is gone":        forTheService + "(A;;FA;;;S-1-5-21-1-2-3-1001)",
		"everyone, through a NULL DACL":  "D:NO_ACCESS_CONTROL",
	} {
		t.Run(name, func(t *testing.T) {
			dir, file := serviceDir(t, sddl)
			good := filepath.Join(dir, "admins")
			if err := WriteFile(good, nil, Options{}); err != nil {
				t.Fatal(err)
			}
			setDACL(t, good, forTheService+admin)
			before, _ := readNamed(t, good)

			restored, err := RestoreAccess(dir, []string{"admins", "state"}, Options{})
			expectErr(t, err, ErrUnsafeAccess)
			if restored != nil || !strings.Contains(err.Error(), file) || !strings.Contains(RepairAdvice(err), "Inspect it") {
				t.Errorf("RestoreAccess = %v, %v; want nothing changed, the file named and no command", restored, err)
			}
			if name == "a group" && !strings.Contains(err.Error(), "not a user account") {
				t.Errorf("RestoreAccess = %v; want it to say that this is no user", err)
			}
			if after, _ := readNamed(t, good); !slices.Equal(after.aces, before.aces) {
				t.Error("a file was changed although another one was refused")
			}
		})
	}
}

// Verify's refusal has a command in the cases RestoreAccess would repair, and in no
// other. Another owner has none, since the command would leave it.
func TestRepairAdviceHasACommandForAdministratorsOnly(t *testing.T) {
	user, guest := currentUserSID(t), guestOf(t)
	const inherited = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	open := func(sid string) string { return forTheService + "(A;;FA;;;" + sid + ")" }
	for name, tc := range map[string]struct {
		file, fileOwner string
		dir, dirOwner   string
		command         bool
	}{
		"a file, an administrator":                   {file: open(user), command: true},
		"a file, a user":                             {file: open(guest)},
		"a file, an administrator and a user":        {file: open(user) + "(A;;FA;;;" + guest + ")"},
		"a file, a group":                            {file: open("BU")},
		"a file, an account that is gone":            {file: open("S-1-5-21-1-2-3-1001")},
		"a file, everyone through a NULL DACL":       {file: "D:NO_ACCESS_CONTROL"},
		"a file an administrator owns":               {file: forTheService, fileOwner: user},
		"a file a user owns":                         {file: forTheService, fileOwner: guest},
		"the directory, an administrator":            {file: forTheService, dir: inherited + "(A;OICI;FA;;;" + user + ")"},
		"the directory, a group":                     {file: forTheService, dir: inherited + "(A;OICI;FA;;;BU)"},
		"the directory, which an administrator owns": {file: forTheService, dirOwner: user},
		"the directory, which a user owns":           {file: forTheService, dirOwner: guest},
	} {
		t.Run(name, func(t *testing.T) {
			dir, file := serviceDir(t, tc.file)
			if tc.fileOwner != "" {
				setOwner(t, file, tc.fileOwner)
			}
			if tc.dir != "" {
				setDACL(t, dir, tc.dir)
				setDACL(t, file, forTheService) // it inherited the directory's
			}
			if tc.dirOwner != "" {
				setOwner(t, dir, tc.dirOwner)
			}
			err := Verify(dir, Options{})
			if err == nil {
				t.Fatal("Verify accepts it; the test shows nothing")
			}
			advice := RepairAdvice(err)
			if command := strings.Contains(advice, "icacls"); command != tc.command {
				t.Errorf("RepairAdvice(%v) = %q; want a command: %v", err, advice, tc.command)
			}
			if inspect := strings.Contains(advice, "Inspect it"); inspect == tc.command {
				t.Errorf("RepairAdvice(%v) = %q; want inspection: %v", err, advice, !tc.command)
			}
		})
	}
}

func TestRestoreAccessRefusesWhatIsNotAFileOfItsOwn(t *testing.T) {
	open := forTheService + "(A;;FA;;;" + currentUserSID(t) + ")"
	outside := func(t *testing.T) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "outside")
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for name, tc := range map[string]struct {
		put  func(t *testing.T, file string) error
		want error
	}{
		"second name":   {func(t *testing.T, file string) error { return os.Link(outside(t), file) }, ErrUnsafeAccess},
		"symbolic link": {func(t *testing.T, file string) error { return os.Symlink(outside(t), file) }, ErrReparsePoint},
		"junction":      {func(t *testing.T, file string) error { makeJunction(t, file, t.TempDir()); return nil }, ErrReparsePoint},
		"directory":     {func(_ *testing.T, file string) error { return os.Mkdir(file, 0o700) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir, file := serviceDir(t, open)
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if err := tc.put(t, file); err != nil {
				t.Fatal(err)
			}
			_, err := RestoreAccess(dir, []string{"state"}, Options{})
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("RestoreAccess = %v; want %v", err, tc.want)
			}
		})
	}
}

func TestRestoreAccessRefusesADirectoryOthersCanChange(t *testing.T) {
	user := currentUserSID(t)
	dir, _ := serviceDir(t, forTheService+"(A;;FA;;;"+user+")")
	setDACL(t, dir, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;"+user+")")
	_, err := RestoreAccess(dir, []string{"state"}, Options{})
	expectErr(t, err, ErrUnsafeAccess)
}

// A refusal that no account explains is not one an administrator's access caused.
func TestOnlyAdministratorsNeedsAnAccount(t *testing.T) {
	refusal := &entryError{path: `C:\state`, err: ErrUnsafeAccess}
	if err := onlyAdministrators(refusal, nil); !errors.Is(err, refusal) {
		t.Errorf("without an account: %v; want the refusal itself", err)
	}
	if err := onlyAdministrators(refusal, []string{currentUserSID(t)}); canOwnAsAdministrators() && err != nil {
		t.Errorf("an administrator: %v", err)
	}
}

// Between the check and the change the name cannot be given to another file.
func TestRestoreAccessHoldsTheFileItJudged(t *testing.T) {
	dir, file := serviceDir(t, forTheService+"(A;;FA;;;"+currentUserSID(t)+")")
	var renamed error
	afterJudge = func() { renamed = os.Rename(file, file+".moved") }
	t.Cleanup(func() { afterJudge = nil })
	if _, err := RestoreAccess(dir, []string{"state"}, Options{}); err != nil {
		t.Fatal(err)
	}
	if renamed == nil {
		t.Error("the file could be renamed while its access was restored")
	}
	if err := Verify(dir, Options{}); err != nil {
		t.Errorf("Verify: %v", err)
	}
}

func TestRestoreAccessOfAnInstallWithoutData(t *testing.T) {
	dir, _ := serviceDir(t, forTheService)
	if restored, err := RestoreAccess(filepath.Join(dir, "not", "there"), []string{"state"}, Options{}); err != nil || restored != nil {
		t.Errorf("RestoreAccess = %v, %v; want nothing to do", restored, err)
	}
}

func TestRestoreAccessTakesPlainNamesOnly(t *testing.T) {
	for _, name := range []string{`..\state`, `sub\state`, "", "state:stream", "x::$DATA"} {
		if _, err := RestoreAccess(t.TempDir(), []string{name}, Options{}); err == nil {
			t.Errorf("%q was accepted", name)
		}
	}
}
