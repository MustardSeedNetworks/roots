// SPDX-License-Identifier: BUSL-1.1

package hostservice

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/windowstest"
)

// serviceArg makes this test binary the service: it is followed by the service's
// name, its folder and the file for what it finds.
const serviceArg = "act-as-the-service"

const firstThing = "first thing in the process"

func TestMain(m *testing.M) {
	if len(os.Args) == 5 && os.Args[1] == serviceArg {
		os.Exit(actAsService(os.Args[2], os.Args[3], os.Args[4]))
	}
	os.Exit(m.Run())
}

// answer is what a process learned about itself.
type answer struct {
	When    string
	PID     uint32
	Self    uint32
	State   uint32
	Refused string
}

type probe struct {
	name, folder, out string
	answers           []answer
}

func (p *probe) ask(when string) {
	status, err := queryService(p.name)
	a := answer{When: when, PID: status.ProcessId, Self: windows.GetCurrentProcessId(), State: status.CurrentState}
	if err = errors.Join(err, checkOn(p.name, p.folder, p.folder)); err != nil {
		a.Refused = err.Error()
	}
	p.answers = append(p.answers, a)
	data, err := json.Marshal(p.answers)
	if err == nil {
		err = os.WriteFile(p.out, data, 0o600)
	}
	if err != nil {
		panic(err) // nobody would learn of the answer
	}
}

func (p *probe) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	p.ask("handler, before it reports anything")
	status <- svc.Status{State: svc.StartPending}
	p.ask("start pending")
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop}
	for request := range requests {
		if request.Cmd == svc.Stop {
			break
		}
	}
	p.ask("asked to stop")
	return false, 0
}

func actAsService(name, folder, out string) int {
	p := &probe{name: name, folder: folder, out: out}
	p.ask(firstThing)
	if err := svc.Run(name, p); err != nil {
		return 1
	}
	return 0
}

func checkOn(name, folder string, used ...string) error {
	return Service{Name: name}.CheckByHand(ByHand{Service: []string{folder}, Used: used, Own: "widget --data-dir <folder>"})
}

// installed registers a service that runs this test binary over folder, and starts
// it. It returns a function that stops it and gives what the service found out.
func installed(t *testing.T, folder string) (name string, stop func() []answer) {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("registers a service, which needs an elevated administrator")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m, err := mgr.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Disconnect() })
	name = "RootsByHand-" + rand.Text()
	out := filepath.Join(t.TempDir(), "answers.json")
	service, err := m.CreateService(name, exe, mgr.Config{StartType: mgr.StartManual}, serviceArg, name, folder, out)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Delete(); _ = service.Close() })
	if err = service.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the service to run", func() bool {
		status, queryErr := service.Query()
		return queryErr == nil && status.State == svc.Running
	})
	stopped := false
	stop = func() []answer {
		if stopped {
			return nil
		}
		stopped = true
		if _, err := service.Control(svc.Stop); err != nil {
			t.Errorf("stop the service: %v", err)
			return nil
		}
		waitFor(t, "the service to end", func() bool {
			status, queryErr := service.Query()
			return queryErr == nil && status.State == svc.Stopped
		})
		// Not before: a file that is being read cannot be written.
		var answers []answer
		data, err := os.ReadFile(out)
		if err = errors.Join(err, json.Unmarshal(data, &answers)); err != nil || len(answers) != 4 {
			t.Errorf("the service found out %+v, %v; want four answers", answers, err)
		}
		return answers
	}
	t.Cleanup(func() { stop() })
	return name, stop
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !done(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited 30 s for %s", what)
		}
	}
}

func programData(t *testing.T) string {
	t.Helper()
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// serviceFolder is a folder as a service has it, for SYSTEM and Administrators alone.
func serviceFolder(t *testing.T) string {
	t.Helper()
	folder := filepath.Join(programData(t), "roots-by-hand-"+rand.Text())
	if err := os.MkdirAll(filepath.Join(folder, "certs"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	run(t, "icacls", folder, "/inheritance:r", "/grant", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F")
	return folder
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	// Clean-up runs commands as well, when the test's context has ended.
	if out, err := exec.CommandContext(context.WithoutCancel(t.Context()), name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

func TestTheServiceNeverRefusesItself(t *testing.T) {
	folder := serviceFolder(t)
	for range 10 {
		_, stop := installed(t, folder)
		answers := stop()
		for _, a := range answers {
			t.Logf("%s: state %d, process %d, self %d", a.When, a.State, a.PID, a.Self)
			// The service manager does not know the process before it reports to it.
			known := a.PID == a.Self || a.PID == 0 && a.When == firstThing
			if a.Refused != "" || !known {
				t.Errorf("%s: %+v; want the service to know itself", a.When, a)
			}
		}
	}
}

func TestBeside(t *testing.T) {
	const self = 7
	unclear := errors.New("unclear")
	status := func(pid, state uint32) windows.SERVICE_STATUS_PROCESS {
		return windows.SERVICE_STATUS_PROCESS{ProcessId: pid, CurrentState: state}
	}
	for name, tc := range map[string]struct {
		status  windows.SERVICE_STATUS_PROCESS
		err     error
		started bool
		want    bool
	}{
		"not installed":           {err: windows.ERROR_SERVICE_DOES_NOT_EXIST},
		"this process":            {status: status(self, windows.SERVICE_START_PENDING)},
		"another process":         {status: status(8, windows.SERVICE_RUNNING), started: true, want: true},
		"stopped, we are started": {status: status(0, windows.SERVICE_STOPPED), started: true},
		"stopped, by hand":        {status: status(0, windows.SERVICE_STOPPED), want: true},
		"starting without a process, we are started": {status: status(0, windows.SERVICE_START_PENDING), started: true},
		"starting without a process, by hand":        {status: status(0, windows.SERVICE_START_PENDING), want: true},
		"may not ask":                                {err: windows.ERROR_ACCESS_DENIED, want: true},
		"no answer, we are started":                  {err: unclear, started: true},
		"no answer, by hand":                         {err: unclear, want: true},
	} {
		if got := beside(tc.status, tc.err, self, func() bool { return tc.started }); got != tc.want {
			t.Errorf("%s: beside = %v, want %v", name, got, tc.want)
		}
	}
}

func TestCheckByHandWithoutTheService(t *testing.T) {
	folder := serviceFolder(t)
	if err := checkOn("RootsByHand-absent", folder, folder); err != nil {
		t.Errorf("no such service: %v, want the folder allowed", err)
	}
}

// names are other names of folder that an administrator can use, by what they are.
func names(t *testing.T, folder string) map[string]string {
	t.Helper()
	links := t.TempDir()
	junction, below := filepath.Join(links, "junction"), filepath.Join(links, "below")
	run(t, "cmd", "/c", "mklink", "/J", junction, folder)
	run(t, "cmd", "/c", "mklink", "/J", below, filepath.Join(folder, "certs"))
	const drive = "R:"
	run(t, "subst", drive, folder)
	t.Cleanup(func() { run(t, "subst", drive, "/D") })
	short := shortName(t, folder)
	if strings.EqualFold(short, folder) {
		t.Fatalf("%s has no short name, so that case shows nothing", folder)
	}
	return map[string]string{
		"itself":                       folder,
		"a folder in it":               filepath.Join(folder, "certs"),
		"a folder to be made in it":    filepath.Join(folder, "new", "certs"),
		"another case":                 strings.ToUpper(folder),
		"with dots":                    folder + `\certs\..`,
		"with slashes":                 filepath.ToSlash(folder),
		"the prefix":                   `\\?\` + folder,
		"a junction":                   junction,
		"below a junction":             filepath.Join(junction, "certs"),
		"to be made below a junction":  filepath.Join(junction, "new"),
		"a junction to a folder in it": below,
		"a short name":                 short,
		"a drive of its own":           drive + `\`,
		"below a drive of its own":     drive + `\certs`,
		"a share of this computer":     `\\localhost\` + strings.Replace(folder, ":", "$", 1),
	}
}

func shortName(t *testing.T, path string) string {
	t.Helper()
	const size = windows.MAX_PATH
	buf := make([]uint16, size)
	if _, err := windows.GetShortPathName(windows.StringToUTF16Ptr(path), &buf[0], size); err != nil {
		t.Fatal(err)
	}
	return windows.UTF16ToString(buf)
}

func TestCheckByHandRefusesTheServicesFolder(t *testing.T) {
	folder := serviceFolder(t)
	name, stop := installed(t, folder)
	own := t.TempDir()
	check := func(t *testing.T) {
		t.Helper()
		for what, used := range names(t, folder) {
			err := checkOn(name, folder, own, "", used)
			want := used + " belongs to the installed service " + name + ". Nothing was changed. The service is meant to run here. If the service is stopped, start it"
			if !errors.Is(err, ErrServiceFolder) || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v; want %q", what, err, want)
			}
		}
		for what, used := range map[string]string{
			"an own folder":       own,
			"one to be made":      filepath.Join(own, "a", "b"),
			"the folder above":    filepath.Dir(folder),
			"a name that goes on": folder + "-mine",
		} {
			if err := checkOn(name, folder, used); err != nil {
				t.Errorf("%s: %v, want it allowed", what, err)
			}
		}
		t.Chdir(filepath.Join(folder, "certs"))
		if err := checkOn(name, folder, "data"); !errors.Is(err, ErrServiceFolder) {
			t.Errorf("relative, in the service's folder: %v, want it refused", err)
		}
	}
	t.Run("running", check)
	stop()
	t.Run("stopped", check)
}

func TestCheckByHandCannotTell(t *testing.T) {
	folder := serviceFolder(t)
	name, _ := installed(t, folder)
	links := t.TempDir()
	gone, dangling := filepath.Join(links, "gone"), filepath.Join(links, "dangling")
	if err := os.Mkdir(gone, 0o700); err != nil {
		t.Fatal(err)
	}
	run(t, "cmd", "/c", "mklink", "/J", dangling, gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	err := checkOn(name, folder, dangling)
	if !errors.Is(err, ErrServiceFolder) || !strings.Contains(err.Error(), "cannot tell whether "+dangling+" belongs to the service "+name) {
		t.Errorf("a link to nothing: %v, want it refused", err)
	}
}

func TestCheckByHandAsAnotherUser(t *testing.T) {
	folder := serviceFolder(t)
	name, _ := installed(t, folder)
	shared := filepath.Join(programData(t), "roots-by-hand-own-"+rand.Text())
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shared) })
	run(t, "icacls", shared, "/grant", "*S-1-5-11:(OI)(CI)F")
	junction := filepath.Join(shared, "junction")
	run(t, "cmd", "/c", "mklink", "/J", junction, folder)
	short := shortName(t, folder)
	windowstest.AsAnotherUser(t, func() {
		if _, err := os.ReadDir(folder); err == nil {
			t.Error("the user can read the service's folder; the test shows nothing")
		}
		status, askErr := queryService(name)
		t.Logf("the service manager's answer to the user: process %d, %v", status.ProcessId, askErr)
		for _, used := range []string{folder, filepath.Join(folder, "certs"), junction, short} {
			if err := checkOn(name, folder, used); !errors.Is(err, ErrServiceFolder) {
				t.Errorf("%s: %v, want it refused", used, err)
			} else if strings.Contains(err.Error(), "installed service") != (askErr == nil) {
				t.Errorf("%s: %v, though the service manager answered %v", used, err, askErr)
			}
		}
		for _, used := range []string{shared, filepath.Join(shared, "certs")} {
			if err := checkOn(name, folder, used); err != nil {
				t.Errorf("an own folder %s: %v, want it allowed", used, err)
			}
		}
		if err := checkOn("RootsByHand-absent", folder, folder); err != nil {
			t.Errorf("no such service: %v, want it allowed", err)
		}
	})
}
