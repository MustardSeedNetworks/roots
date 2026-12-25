// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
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

// setOwner goes through icacls, which turns on the privilege to name an owner who is
// neither the running account nor one of its groups.
func setOwner(t *testing.T, path, sid string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "icacls", path, "/setowner", "*"+sid).CombinedOutput(); err != nil {
		t.Fatalf("set the owner of %s: %v: %s", path, err, out)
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
			if name == "a user who is no administrator" && !strings.Contains(err.Error(), "; that is ") {
				t.Errorf("RestoreAccess = %v; want it to say who that account is", err)
			}
			if name == "beside an administrator" && !strings.Contains(err.Error(), "; it is also open to ") {
				t.Errorf("RestoreAccess = %v; want the two accounts kept apart", err)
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
// other.
func TestRepairAdviceHasACommandForAdministratorsOnly(t *testing.T) {
	user, guest := currentUserSID(t), guestOf(t)
	const private = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	open := func(sid string) string { return forTheService + "(A;;FA;;;" + sid + ")" }
	for name, tc := range map[string]struct {
		file, fileOwner string
		dir, dirOwner   string
		sub             string
		command         string
	}{
		"a file, an administrator":                   {file: open(user), command: "icacls"},
		"a file, a user":                             {file: open(guest)},
		"a file, an administrator and a user":        {file: open(user) + "(A;;FA;;;" + guest + ")"},
		"a file, a group":                            {file: open("BU")},
		"a file, an account that is gone":            {file: open("S-1-5-21-1-2-3-1001")},
		"a file, everyone through a NULL DACL":       {file: "D:NO_ACCESS_CONTROL"},
		"a file an administrator owns":               {fileOwner: user, command: "takeown"},
		"a file an administrator owns, and a user":   {file: open(guest), fileOwner: user},
		"a file a user owns":                         {fileOwner: guest},
		"a folder in it, an administrator":           {sub: private + "(A;OICI;FA;;;" + user + ")", command: "icacls"},
		"a folder in it, a user":                     {sub: private + "(A;OICI;FA;;;" + guest + ")"},
		"the directory, an administrator":            {dir: private + "(A;OICI;FA;;;" + user + ")"},
		"the directory, a group":                     {dir: private + "(A;OICI;FA;;;BU)"},
		"the directory, which an administrator owns": {dirOwner: user},
		"the directory, which a user owns":           {dirOwner: guest},
	} {
		t.Run(name, func(t *testing.T) {
			dir, file := serviceDir(t, forTheService)
			if tc.sub != "" {
				sub := filepath.Join(dir, "sub")
				if err := Ensure(sub, Options{}); err != nil {
					t.Fatal(err)
				}
				setDACL(t, sub, tc.sub)
			}
			if tc.dir != "" {
				setDACL(t, dir, tc.dir)
			}
			if tc.dirOwner != "" {
				setOwner(t, dir, tc.dirOwner)
			}
			if tc.file != "" {
				setDACL(t, file, tc.file)
			}
			if tc.fileOwner != "" {
				setOwner(t, file, tc.fileOwner)
			}
			expectAdvice(t, Verify(dir, Options{}), tc.command)
		})
	}
}

// expectAdvice checks that the advice for err has command, or none and says to
// inspect.
func expectAdvice(t *testing.T, err error, command string) {
	t.Helper()
	if err == nil {
		t.Fatal("Verify accepts it; the test shows nothing")
	}
	want := command
	if want == "" {
		want = "Inspect it"
	}
	advice := RepairAdvice(err)
	if !strings.Contains(advice, want) || command == "" && strings.Contains(advice, "try again") {
		t.Errorf("RepairAdvice(%v) = %q; want %q in it", err, advice, want)
	}
}

// Verify does not ask for the groups of an account, which a service that starts
// would wait for, and RepairAdvice does not wait for long.
func TestRepairAdviceWithoutAnAnswerAboutTheGroups(t *testing.T) {
	dir, _ := serviceDir(t, forTheService+"(A;;FA;;;"+currentUserSID(t)+")")
	t.Cleanup(func() { groupsOf = localGroups })
	done := make(chan struct{})
	defer close(done)
	for name, answer := range map[string]func(string) ([]string, error){
		"an error":  func(string) ([]string, error) { return nil, windows.ERROR_NO_SUCH_DOMAIN },
		"no answer": func(string) ([]string, error) { <-done; return nil, windows.ERROR_NO_SUCH_DOMAIN },
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Bool
			groupsOf = func(account string) ([]string, error) { asked.Store(true); return answer(account) }
			err := Verify(dir, Options{})
			if asked.Load() {
				t.Error("Verify asked for the groups")
			}
			expectAdvice(t, err, "")
			if !asked.Load() {
				t.Error("RepairAdvice did not ask for the groups; the test shows nothing")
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
		"second name": {func(t *testing.T, file string) error {
			// A hard link stays on one drive, and the temp folder can be on another.
			_, other := serviceDir(t, open)
			return os.Link(other, file)
		}, ErrUnsafeAccess},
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

const dirForTheService = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

func TestRestoreDirAccessTakesAnAdministratorsAccountOff(t *testing.T) {
	user := currentUserSID(t)
	for name, owner := range map[string]string{"grantee": sidAdministrators, "owner too": user} {
		t.Run(name, func(t *testing.T) {
			parent, _ := serviceDir(t, forTheService)
			dir := filepath.Join(parent, "certs")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			setDACL(t, dir, dirForTheService+"(A;OICI;FA;;;"+user+")")
			setOwner(t, dir, owner)
			if err := Verify(parent, Options{}); err == nil {
				t.Fatal("Verify accepts the directory as it is; the test shows nothing")
			}
			if changed, err := RestoreDirAccess(dir, Options{}); err != nil || !changed {
				t.Fatalf("RestoreDirAccess = %v, %v; want it changed", changed, err)
			}
			if err := Verify(parent, Options{}); err != nil {
				t.Errorf("Verify: %v", err)
			}
			d, control := readNamed(t, dir)
			if d.owner != sidAdministrators || !slices.Equal(grantees(d), wantGrantees(sidSystem, sidAdministrators)) || control&windows.SE_DACL_PROTECTED == 0 {
				t.Errorf("the directory has %+v, control %#x; want what Ensure gives", d, control)
			}
			if changed, err := RestoreDirAccess(dir, Options{}); err != nil || changed {
				t.Errorf("second RestoreDirAccess = %v, %v; want nothing to do", changed, err)
			}
		})
	}
}

func TestRestoreDirAccessRefuses(t *testing.T) {
	admin := "(A;OICI;FA;;;" + currentUserSID(t) + ")"
	for name, tc := range map[string]struct {
		put  func(t *testing.T, parent, dir string)
		want error
	}{
		"a user who is no administrator": {func(t *testing.T, _, dir string) {
			setDACL(t, dir, dirForTheService+admin+"(A;OICI;FA;;;"+guestOf(t)+")")
		}, ErrUnsafeAccess},
		"a junction": {func(t *testing.T, _, dir string) {
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
			makeJunction(t, dir, t.TempDir())
		}, ErrReparsePoint},
		"a parent others can change": {func(t *testing.T, parent, dir string) {
			setDACL(t, dir, dirForTheService+admin)
			setDACL(t, parent, dirForTheService+"(A;OICI;FA;;;"+guestOf(t)+")")
		}, ErrUnsafeAccess},
	} {
		t.Run(name, func(t *testing.T) {
			parent, _ := serviceDir(t, forTheService)
			dir := filepath.Join(parent, "certs")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			setOwner(t, dir, sidAdministrators)
			tc.put(t, parent, dir)
			before, _ := readNamed(t, dir)
			changed, err := RestoreDirAccess(dir, Options{})
			if changed || !errors.Is(err, tc.want) {
				t.Errorf("RestoreDirAccess = %v, %v; want %v", changed, err, tc.want)
			}
			if after, _ := readNamed(t, dir); !slices.Equal(grantees(after), grantees(before)) {
				t.Errorf("it changed from %+v to %+v", before, after)
			}
		})
	}
}

func TestRestoreDirAccessOfAnInstallWithoutData(t *testing.T) {
	parent, _ := serviceDir(t, forTheService)
	for _, dir := range []string{filepath.Join(parent, "absent"), filepath.Join(parent, "not", "there")} {
		if changed, err := RestoreDirAccess(dir, Options{}); err != nil || changed {
			t.Errorf("RestoreDirAccess(%s) = %v, %v; want nothing to do", dir, changed, err)
		}
	}
}
