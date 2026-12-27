// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/windowstest"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// trustedDir is in Program Files, where the program's folder is made: a user's own
// temporary directory is one that somebody else can change.
func trustedDir(t *testing.T) string {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		if os.Getenv("CI") != "" {
			t.Fatal("CI has to run this elevated")
		}
		t.Skip("needs an elevated token to write to Program Files")
	}
	if err := securedir.OwnFilesAsAdministrators(); err != nil {
		t.Fatal(err)
	}
	programs, err := programFiles()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(programs, "msihelper-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if removeErr := os.RemoveAll(dir); removeErr != nil {
			t.Error(removeErr)
		}
	})
	return dir
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", at, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
}

func TestOnlyAdministratorsOpenTheFolder(t *testing.T) {
	parent, exe := programs(t)
	dir := Product{Name: "P", Version: "1"}.folder(parent)
	if err := place(dir, exe, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	windowstest.AsAnotherUser(t, func() {
		if _, err := os.ReadDir(dir); err == nil {
			t.Error("another user can list the folder")
		}
		if _, err := os.ReadFile(filepath.Join(dir, programName)); err == nil {
			t.Error("another user can read the program")
		}
		if err := os.WriteFile(filepath.Join(dir, "foreign.dll"), nil, 0o600); err == nil {
			t.Error("another user can write into the folder")
		}
	})
}

// openToAll is the real ProgramData. What the test makes there has name in its own.
func openToAll(t *testing.T, name string) string {
	t.Helper()
	dir, err := programData()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		made, err := filepath.Glob(filepath.Join(dir, "*"+name+"*"))
		for _, path := range made {
			err = errors.Join(err, os.RemoveAll(path))
		}
		if err != nil {
			t.Error(err)
		}
	})
	return dir
}

// letOthersChange also lets them delete and rename what is in dir.
func letOthersChange(t *testing.T, dir string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "icacls", dir, "/grant", "*S-1-5-32-545:(OI)(CI)(M,DC)").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v: %s", err, out)
	}
}

func TestAFolderThatOthersCanChangeIsRefused(t *testing.T) {
	parent, exe := programs(t)
	dir := Product{Name: "P", Version: "1"}.folder(parent)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	letOthersChange(t, dir)
	if err := place(dir, exe, &strings.Builder{}); err == nil {
		t.Error("place used the folder")
	}
	if _, err := os.Lstat(dir); err != nil {
		t.Errorf("the folder is gone: %v", err)
	}
}

// The step as the package runs it, with the real Program Files.
func TestMainPlacesAndDrops(t *testing.T) {
	trustedDir(t)
	p := widget
	p.Name, p.Version = "msihelper-test", "1"
	product := encode(encoded(t, p))
	programs, err := programFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name string
		left bool
	}{{"Place", true}, {"Place", true}, {"Drop", false}, {"Drop", false}} {
		var out strings.Builder
		if code := Main(product, []string{step.name}, &out); code != 0 {
			t.Fatalf("%s = %d: %s", step.name, code, out.String())
		}
		_, err = os.Lstat(filepath.Join(programs, "msihelper-test-setup-1", programName))
		if (err == nil) != step.left {
			t.Errorf("after %s: %v", step.name, err)
		}
	}
}

// hold keeps path from being removed: it is open, and not shared.
func hold(t *testing.T, path string) (letGo func()) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !inUse(path) {
		t.Error("inUse does not see it")
	}
	open := true
	letGo = func() {
		if open {
			open = false
			_ = windows.CloseHandle(handle)
		}
	}
	t.Cleanup(letGo)
	return letGo
}

// newFiles is how many programs that Windows has never run are started.
const newFiles = 3

// installedProgram is a real program in the product's folder, for a setup on this computer.
func installedProgram(t *testing.T) (s setup, program string) {
	t.Helper()
	s, _, _ = setupTest(t)
	program = filepath.Join(makeDir(t, filepath.Dir(s.own), "Widget"), s.Program)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = copyProgram(program, exe); err != nil {
		t.Fatal(err)
	}
	s.system = systemOf(s.Product)
	if err = s.change(func(f *findings) { f.Program = program }); err != nil {
		t.Fatal(err)
	}
	return s, program
}

// Real copies of a program: one that is started as the update goes on.
func TestOnlyTheUpdateGoesOnRunning(t *testing.T) {
	s, program := installedProgram(t)
	ended := map[string]chan struct{}{}
	for _, argument := range []string{"serve", "update"} {
		cmd := exec.CommandContext(t.Context(), program, argument)
		cmd.Env = append(os.Environ(), answerEnv+"=hangs")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = cmd.Wait() // it is ended, so this is an error
		}()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		ended[argument] = done
	}
	if err := stopPrograms(s); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended["serve"]:
	case <-time.After(10 * time.Second):
		t.Error("the other copy is still running")
	}
	select {
	case <-ended["update"]:
		t.Error("the update was ended")
	default:
	}
	if !inUse(program) {
		t.Error("the file of a running program is not in use")
	}
	s.end(func(path string) bool { return path == program }, func(process) bool { return true })
	<-ended["update"]
}

// Windows' own command line starts the second copy when the first has been ended. The
// step comes while the first is still starting: from a new file that takes a moment, in
// which the file is in use and no program can be seen. Waiting for that moment can keep
// the first copy from starting. The command line says so then, and it is done again.
func TestTheNextCopyOfACommandLineIsEndedToo(t *testing.T) {
	s, program := installedProgram(t)
	image, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	commands := filepath.Join(t.TempDir(), "twice.cmd")
	line := `"` + program + `" serve` + "\r\n"
	if err = os.WriteFile(commands, []byte("@echo off\r\n"+line+line), 0o600); err != nil {
		t.Fatal(err)
	}
	for done, refused := 0, 0; done < newFiles; {
		if err = securedir.WriteFile(program, append(image, rand.Text()...), securedir.Options{}); err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		s.out = &out
		cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", commands)
		cmd.Env = append(os.Environ(), answerEnv+"=hangs")
		said, err := os.Create(filepath.Join(t.TempDir(), "said"))
		if err != nil {
			t.Fatal(err)
		}
		defer said.Close()
		cmd.Stdout, cmd.Stderr = said, said
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		over := make(chan struct{})
		go func() {
			defer close(over)
			_ = cmd.Wait() // its copies are ended, so this is an error
		}()
		for end := time.Now().Add(10 * time.Second); !isStarted(program); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the first copy did not start")
			}
		}
		if err = stopPrograms(s); err != nil {
			t.Fatal(err)
		}
		select {
		case <-over:
		case <-time.After(10 * time.Second):
			t.Fatalf("the command line is still running. The step says:\n%s", &out)
		}
		why, err := os.ReadFile(said.Name())
		if err != nil {
			t.Fatal(err)
		}
		ended := strings.Count(out.String(), "Ending ")
		if ended == 1 && len(why) > 0 && refused < 5 && !inUse(program) {
			refused++
			t.Logf("a copy was not started: %s", why)
			continue
		}
		if ended != 2 || inUse(program) {
			t.Fatalf("in use: %t. The step says:\n%s\nThe command line says:\n%s", inUse(program), &out, why)
		}
		done++
	}
}

// Somebody who reads the program's file, as a virus scanner does, is not waited for.
func TestAReaderOfTheProgramIsNotWaitedFor(t *testing.T) {
	s, program := installedProgram(t)
	reader, err := os.Open(program)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	began := time.Now()
	if err = stopPrograms(s); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took >= quietTime {
		t.Errorf("it took %s", took)
	}
}

const administrators, users = "S-1-5-32-544", "S-1-5-32-545"

func setOwner(t *testing.T, path, sid string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "icacls", path, "/setowner", "*"+sid, "/L").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v: %s", err, out)
	}
}

func TestThePurgeGoesByTheOwner(t *testing.T) {
	s, _, _, elsewhere := purgeTest(t)
	foreign := makeDir(t, filepath.Dir(s.data), "."+s.updater()+"-rollback")
	setOwner(t, foreign, users)
	link(t, elsewhere, s.data)
	setOwner(t, s.data, users)
	if err := errors.Join(purgeUpdater(s), purgeData(s)); err != nil {
		t.Fatal(err)
	}
	for step, path := range map[string]string{"PurgeUpdater": foreign, "PurgeData": s.data} {
		if left := mustFind(t, s).Left[step]; !strings.HasPrefix(left, path+" was not removed") || !strings.Contains(left, users) || !isThere(path) {
			t.Errorf("somebody else's: left %q, there %t", left, isThere(path))
		}
	}
	if left := mustFind(t, s).Left["PurgeData"]; !strings.Contains(left, "it leads to "+elsewhere) {
		t.Errorf("somebody else's link: left %q", left)
	}
	setOwner(t, s.data, administrators)
	if err := purgeData(s); err != nil {
		t.Fatal(err)
	}
	if left := mustFind(t, s).Left["PurgeData"]; !strings.Contains(left, "it leads to "+elsewhere) || strings.Contains(left, "rmdir") || !isThere(s.data) {
		t.Errorf("an administrator's link: left %q, there %t", left, isThere(s.data))
	}
	// One that nobody else can change passes every check but the comparison of the paths.
	if out, err := exec.CommandContext(t.Context(), "icacls", s.data, "/inheritance:r", "/grant", "*"+administrators+":F", "/L").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v: %s", err, out)
	}
	if err := purgeData(s); err != nil {
		t.Fatal(err)
	}
	if left := mustFind(t, s).Left["PurgeData"]; !strings.Contains(left, "because it leads to "+elsewhere) || !isThere(s.data) {
		t.Errorf("a link that only administrators change: left %q, there %t", left, isThere(s.data))
	}
	// A folder that somebody else made under the name stays, whoever can change it.
	if err := os.Remove(s.data); err != nil {
		t.Fatal(err)
	}
	makeDir(t, s.data)
	letOthersChange(t, s.data)
	setOwner(t, s.data, users)
	if err := purgeData(s); err != nil {
		t.Fatal(err)
	}
	if left := mustFind(t, s).Left["PurgeData"]; !strings.HasPrefix(left, s.data+` belongs to BUILTIN\Users, so it was left`) || !isThere(filepath.Join(s.data, "file")) {
		t.Errorf("somebody else's folder: left %q, there %t", left, isThere(filepath.Join(s.data, "file")))
	}
	// A folder above that is somebody else's says nothing about who made the data.
	parent := makeDir(t, filepath.Dir(filepath.Dir(s.own)), "programdata")
	s.data = makeDir(t, parent, "data")
	setOwner(t, parent, users)
	if err := errors.Join(purgeUpdater(s), purgeData(s)); err != nil {
		t.Fatal(err)
	}
	if left := mustFind(t, s).Left; left["PurgeUpdater"] == "" || !strings.HasPrefix(left["PurgeData"], s.data) || !isThere(s.data) {
		t.Errorf("a parent that is somebody else's: left %v, there %t", left, isThere(s.data))
	}
}

func TestAFileOfTheUpdatersThatIsHeldIsReported(t *testing.T) {
	s, _, _, _ := purgeTest(t)
	foreign := filepath.Join(filepath.Dir(s.data), "."+s.updater()+"-update-1")
	if err := os.WriteFile(foreign, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	hold(t, foreign)
	if err := purgeUpdater(s); err != nil {
		t.Fatal(err)
	}
	if left := mustFind(t, s).Left; !strings.HasPrefix(left["PurgeUpdater"], foreign+" could not be removed") || strings.Contains(left["PurgeUpdater"], "rmdir") {
		t.Errorf("left %v", left)
	}
}

func TestTheRequestGoesFromDataThatAnAdministratorMoved(t *testing.T) {
	s, _, _ := setupTest(t)
	makeDir(t, s.data)
	waits := requestIn(t, filepath.Dir(s.data), "elsewhere")
	link(t, filepath.Dir(waits), filepath.Join(s.data, "data"))
	setOwner(t, filepath.Join(s.data, "data"), administrators)
	if err := dropRequest(s); err != nil || isThere(waits) || !isThere(filepath.Join(s.data, "data", "file")) || len(mustFind(t, s).Left) != 0 {
		t.Errorf("dropRequest = %v, there %t, left %v", err, isThere(waits), mustFind(t, s).Left)
	}
	// The disk with the data is not there.
	if err := os.RemoveAll(filepath.Dir(waits)); err != nil {
		t.Fatal(err)
	}
	if err := dropRequest(s); err != nil || !strings.Contains(mustFind(t, s).Left["DiscardSettings"], filepath.Dir(waits)+", which is not there") {
		t.Errorf("without the disk: %v, left %v", err, mustFind(t, s).Left)
	}
}

func TestPurgeDataNamesWhereALinkLed(t *testing.T) {
	s, _, _, elsewhere := purgeTest(t)
	below := filepath.Join(makeDir(t, s.data), "data")
	kept := makeDir(t, filepath.Dir(elsewhere), "."+s.updater()+"-rollback")
	purge := func(owner string) string {
		t.Helper()
		makeDir(t, s.data)
		link(t, elsewhere, below)
		setOwner(t, below, owner)
		if err := purgeData(s); err != nil || isThere(s.data) || !isThere(filepath.Join(elsewhere, "file")) || !isThere(kept) {
			t.Fatalf("err %v, there %t, the copy there %t", err, isThere(s.data), isThere(kept))
		}
		return mustFind(t, s).Left["PurgeData"]
	}
	if left := purge(administrators); !strings.HasPrefix(left, below+" led to "+elsewhere+". The data are still there") || !strings.HasSuffix(left, kept) {
		t.Errorf("an administrator's link: left %q", left)
	}
	if left := purge(users); !strings.HasPrefix(left, below+" led to "+elsewhere) || !strings.Contains(left, "should look at what is in it") {
		t.Errorf("somebody else's link: left %q", left)
	}
}
