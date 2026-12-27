// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/truststore"
)

// fakeSystem is a [system] with what the package has put on it.
type fakeSystem struct {
	service  string
	tasks    map[string]bool // whether each is on
	trusts   string
	programs []process // those that run
	starters []process // one of them starts each time a program was ended
	late     int       // the look that shows a starter, counted from the last end; 0 is at once
	looks    int
	stays    uint32 // which of them cannot be ended
	updating uint32 // which of them is the product's update
	unread   int    // how often a program's arguments cannot be read yet
	held     bool   // whether the program's file is, until one is ended
	ended    bool   // whether one was
	refused  bool   // whether a look could have kept the next one from starting
	busy     int    // how often a file is still in use
	events   []string
	others   []entry // the versions that are installed
	broken   string
}

func (f *fakeSystem) fails(what string) error {
	if f.broken == what {
		return errBroken
	}
	return nil
}

func (f *fakeSystem) running(want func(path string) bool) ([]process, error) {
	f.looks++
	if len(f.starters) > 0 && f.looks == f.late {
		f.programs, f.starters = append(f.programs, f.starters[0]), f.starters[1:]
	}
	var found []process
	for _, p := range f.programs {
		if want(p.path) {
			found = append(found, p)
		}
	}
	return found, f.fails("running")
}

func (f *fakeSystem) isUpdate(p process) (bool, error) {
	if f.unread > 0 {
		f.unread--
		return false, errBroken
	}
	return p.id == f.updating, nil
}

func (f *fakeSystem) versions(string) ([]entry, error) { return f.others, f.fails("versions") }

func (f *fakeSystem) isStarted(string) bool {
	f.refused = f.refused || f.ended && len(f.starters) > 0
	return f.held
}

func (f *fakeSystem) kill(p process) error {
	if err := f.fails("kill"); err != nil || p.id == f.stays {
		return errBroken
	}
	f.looks, f.held, f.ended = 0, false, true
	f.programs = slices.DeleteFunc(f.programs, func(other process) bool { return other == p })
	if len(f.starters) > 0 && f.late == 0 {
		f.programs, f.starters = append(f.programs, f.starters[0]), f.starters[1:]
	}
	return nil
}

func (f *fakeSystem) report(_, text string) error {
	f.events = append(f.events, text)
	return nil
}

func (f *fakeSystem) inUse(string) bool {
	f.busy--
	return f.busy >= 0
}

func (f *fakeSystem) serviceProgram() (string, error) { return f.service, f.fails("service") }
func (f *fakeSystem) taskExists(name string) (bool, error) {
	_, ok := f.tasks[name]
	return ok, nil
}
func (f *fakeSystem) taskEnabled(name string) (bool, error) { return f.tasks[name], nil }
func (f *fakeSystem) enableTask(name string, on bool) error {
	if err := f.fails("enable"); err != nil {
		return err
	}
	f.tasks[name] = on
	return nil
}

func (f *fakeSystem) createTask(name, definition string) error {
	data, err := os.ReadFile(definition)
	f.tasks[name] = !strings.Contains(strings.ReplaceAll(string(data), "\x00", ""), "<Enabled>false")
	return errors.Join(err, f.fails("create"))
}

func (f *fakeSystem) deleteTask(name string) error {
	if err := f.fails("delete"); err != nil {
		return err
	}
	delete(f.tasks, name)
	return nil
}

func (f *fakeSystem) trusted(fingerprint string) (string, error) {
	if f.trusts == fingerprint && fingerprint != "" {
		return "THUMB", f.fails("trusted")
	}
	return "", f.fails("trusted")
}

// setupTest is a setup after the step "Place". The product's program is this test's
// own, which does what [answerEnv] says.
func setupTest(t *testing.T) (setup, *fakeSystem, *strings.Builder) {
	t.Helper()
	parent, exe := programs(t)
	own := widget.folder(parent)
	if err := place(own, exe, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := widget
	p.Program = filepath.Base(program)
	f := &fakeSystem{service: program, tasks: map[string]bool{p.UpdateTask: true, p.BootTask: true}}
	var out strings.Builder
	s := setup{Product: p, system: f, own: own, data: filepath.Join(filepath.Dir(parent), "data"), out: &out}
	return s, f, &out
}

func mustFind(t *testing.T, s setup) findings {
	t.Helper()
	f, err := s.found()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

const answerEnv = "MSIHELPER_TEST_ANSWER"

// TestMain is the product's program when a step starts it.
func TestMain(m *testing.M) {
	switch answer := os.Getenv(answerEnv); {
	case answer == "" && len(os.Args) == 3 && os.Args[1] == "update":
		// A scheduled task has started it.
		if !strings.HasPrefix(os.Args[2], "--") {
			if _, err := os.MkdirTemp(os.Args[2], "run"); err != nil {
				panic(err)
			}
		}
	case answer == "" || len(os.Args) < 2 || strings.HasPrefix(os.Args[1], "-test."):
		os.Exit(m.Run())
	case answer == "leaves a child":
		child := exec.CommandContext(context.Background(), os.Args[0], "child")
		child.Env = append(os.Environ(), answerEnv+"=hangs")
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			panic(err)
		}
		fmt.Println("child", child.Process.Pid)
		os.Exit(exitUnfinished)
	case answer == "hangs":
		time.Sleep(time.Minute)
	default:
		fmt.Println("asked:", strings.Join(os.Args[1:], " "))
		code := 0
		_, _ = fmt.Sscan(answer, &code)
		os.Exit(code)
	}
}

func TestFindTakesOnlyTheServicesOwnProgram(t *testing.T) {
	s, f, _ := setupTest(t)
	good := f.service
	for name, test := range map[string]struct{ service, noted, broken, want, says string }{
		"as installed":                 {service: good, want: good},
		"in another folder":            {service: good, noted: good + "x", want: good},
		"another program":              {service: filepath.Join(filepath.Dir(good), "other"), noted: good, says: "not the product's"},
		"the program's name and more":  {service: good + ".old", says: "not the product's"},
		"no full path":                 {service: filepath.Base(good), says: "full path"},
		"through another folder":       {service: filepath.Dir(good) + "/../" + filepath.Base(good), says: "full path"},
		"on another computer":          {service: `\\server\share\` + filepath.Base(good), says: "full path"},
		"no service, first time":       {},
		"no service, after a cut-off":  {noted: good, want: good},
		"no service, and a wrong note": {noted: filepath.Base(good), says: "cut off"},
		"the service cannot be read":   {service: good, noted: good, broken: "service", says: errBroken.Error()},
	} {
		if err := s.change(func(f *findings) { f.Program = test.noted }); err != nil {
			t.Fatal(err)
		}
		f.service, f.broken = test.service, test.broken
		err := find(s)
		if got := mustFind(t, s).Program; got != test.want {
			t.Errorf("%s: noted %q, want %q", name, got, test.want)
		}
		if (err == nil) != (test.says == "") || err != nil && !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: %v, want %q", name, err, test.says)
		}
		if program, err := s.program(); (err == nil) != (test.want != "") {
			t.Errorf("%s: a later step gets %q, %v", name, program, err)
		}
	}
}

func TestFindingsSurviveAnotherPlaceAndGoWithTheFolder(t *testing.T) {
	s, _, _ := setupTest(t)
	if err := find(s); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = place(s.own, exe, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if err = place(s.own, exe+".missing", &strings.Builder{}); err == nil {
		t.Error("place without a program succeeded")
	}
	if mustFind(t, s).Program == "" {
		t.Error("the next try does not know the program any more")
	}
	if err = errors.Join(drop(s.own), place(s.own, exe, &strings.Builder{})); err != nil {
		t.Fatal(err)
	}
	if got := mustFind(t, s); got.Program != "" {
		t.Errorf("after the folder went: %+v", got)
	}
}

func TestCheckUpdate(t *testing.T) {
	answerTimeout = 5 * time.Second
	defer func() { answerTimeout = 2 * time.Minute }()
	for answer, test := range map[string]struct {
		refuses bool
		says    string
	}{
		"0":     {false, "asked: update --unfinished"},
		"1":     {false, ""},
		"3":     {true, ""},
		"4":     {true, ""},
		"hangs": {false, "did not finish in time"},
	} {
		s, f, out := setupTest(t)
		f.tasks[s.BootTask] = false // the operator's choice
		t.Setenv(answerEnv, answer)
		if err := find(s); err != nil {
			t.Fatal(err)
		}
		err := checkUpdate(s)
		if errors.Is(err, errUnfinished) != test.refuses || !strings.Contains(out.String(), test.says) {
			t.Errorf("answer %s: %v, %q", answer, err, out)
		}
		if f.tasks[s.UpdateTask] != test.refuses || f.tasks[s.BootTask] {
			t.Errorf("answer %s: tasks %v", answer, f.tasks)
		}
	}
}

// The first try switched the tasks off, so the second finds them off.
func TestPausedTasksAreResumedAfterACutOff(t *testing.T) {
	s, f, _ := setupTest(t)
	f.tasks[s.BootTask] = false
	for range 2 {
		if err := pauseTasks(s); err != nil {
			t.Fatal(err)
		}
	}
	if f.tasks[s.UpdateTask] {
		t.Error("the task is still on")
	}
	f.broken = "enable"
	if err := resumeTasks(s); err == nil {
		t.Error("resumeTasks hides that it failed")
	}
	f.broken = ""
	for range 2 {
		if err := resumeTasks(s); err != nil {
			t.Fatal(err)
		}
	}
	if !f.tasks[s.UpdateTask] || f.tasks[s.BootTask] {
		t.Errorf("tasks = %v", f.tasks)
	}
}

func TestAnUpgradeLeavesTasksOffThatSomebodySwitchedOff(t *testing.T) {
	s, f, _ := setupTest(t)
	f.tasks[s.BootTask] = false
	for range 2 {
		if err := setTasks(s); err != nil {
			t.Fatal(err)
		}
		if !f.tasks[s.UpdateTask] || f.tasks[s.BootTask] {
			t.Errorf("tasks = %v", f.tasks)
		}
	}
	// An uninstall of another version, which was cut off after it paused them.
	older := s
	older.Version = "0.9"
	older.own = older.folder(filepath.Dir(s.own))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(place(older.own, exe, &strings.Builder{}), pauseTasks(older)); err != nil {
		t.Fatal(err)
	}
	if err = setTasks(s); err != nil {
		t.Fatal(err)
	}
	if !f.tasks[s.UpdateTask] || f.tasks[s.BootTask] {
		t.Errorf("after the cut-off uninstall: tasks = %v", f.tasks)
	}
	f.tasks[s.UpdateTask] = false // somebody does, later
	if err = setTasks(s); err != nil {
		t.Fatal(err)
	}
	if f.tasks[s.UpdateTask] {
		t.Error("what the uninstall paused is remembered for good")
	}
}

// The installer reads until nobody has its output open any more, without a limit.
func TestWhatTheProductStartedDoesNotHoldTheInstaller(t *testing.T) {
	delay, limit := outputDelay, answerTimeout
	// The limit passes after the program ended, while its output is still open.
	outputDelay, answerTimeout = 11*time.Second, 10*time.Second
	t.Cleanup(func() { outputDelay, answerTimeout = delay, limit })
	t.Setenv(answerEnv, "leaves a child")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	installer, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer installer.Close()
	code, err := ask(out, exe, "update")
	if err = errors.Join(err, out.Close()); err != nil || code != exitUnfinished {
		t.Errorf("ask = %d, %v", code, err)
	}
	if err = installer.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Logf("no deadline here: %v", err) // the test's own limit ends it then
	}
	said, err := io.ReadAll(installer)
	if err != nil {
		t.Errorf("the output is still open: %v", err)
	}
	var pid int
	if _, err = fmt.Sscanf(string(said), "child %d", &pid); err != nil {
		t.Fatalf("said %q: %v", said, err)
	}
	child, err := os.FindProcess(pid)
	if err == nil {
		err = child.Kill()
	}
	if err != nil {
		t.Errorf("the child was not running: %v", err)
	}
}

func TestSetAndRemoveTasks(t *testing.T) {
	s, f, _ := setupTest(t)
	clear(f.tasks)
	for range 2 {
		if err := setTasks(s); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.tasks) != 2 {
		t.Errorf("tasks = %v", f.tasks)
	}
	f.broken = "delete"
	if err := removeTasks(s); err != nil {
		t.Fatal(err)
	}
	if left := mustFind(t, s).Left["RemoveTasks"]; strings.Count(left, "schtasks /Delete") != 2 || !strings.Contains(left, s.BootTask) {
		t.Errorf("left = %q", left)
	}
	f.broken = ""
	if err := removeTasks(s); err != nil || len(f.tasks) != 0 || len(mustFind(t, s).Left) != 0 {
		t.Errorf("removeTasks: %v, tasks %v, left %v", err, f.tasks, mustFind(t, s).Left)
	}
	f.service = filepath.Join(filepath.Dir(f.service), "It's 100% R&D", s.Program)
	if err := setTasks(s); err != nil {
		t.Errorf("setTasks with a percent sign: %v", err)
	}
	f.service = filepath.Join(filepath.Dir(f.service), "%TEMP%", s.Program)
	if err := setTasks(s); err == nil || !strings.Contains(err.Error(), "percent signs") {
		t.Errorf("setTasks with what can be a variable: %v", err)
	}
	f.service = ""
	if err := setTasks(s); err == nil {
		t.Error("setTasks without a service succeeded")
	}
}

func TestUntrustLooksItselfWhetherTheCertificateIsGone(t *testing.T) {
	block := func(kind, content string) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: []byte(content)}))
	}
	certificate, another := block("CERTIFICATE", "the product's"), block("CERTIFICATE", "another")
	fingerprint, second := httpserver.Fingerprint([]byte("the product's")), httpserver.Fingerprint([]byte("another"))
	for name, test := range map[string]struct {
		answer, record, trusts, broken string
		noProgram                      bool
		left                           []string
	}{
		"gone":                            {answer: "0", record: certificate},
		"never trusted":                   {answer: "0"},
		"it says so, but it is not gone":  {answer: "0", record: certificate, trusts: fingerprint, left: []string{"certutil -delstore Root THUMB"}},
		"it failed, but it is gone":       {answer: "1", record: certificate, left: []string{"certlm.msc", "ended with 1"}},
		"the second is still there":       {answer: "1", record: certificate + another, trusts: second, left: []string{"THUMB", "certlm.msc"}},
		"it hides the second":             {answer: "0", record: certificate + another, trusts: second, left: []string{"THUMB"}},
		"a key is on the record":          {answer: "0", record: certificate + block("PRIVATE KEY", "x"), left: []string{"certlm.msc"}},
		"the record is too large":         {answer: "0", record: certificate + strings.Repeat(" ", maxRecord), left: []string{"too large"}},
		"it failed, without a record":     {answer: "1", left: []string{"certlm.msc", "ended with 1"}},
		"the program is not known":        {noProgram: true, record: certificate, trusts: fingerprint, left: []string{"THUMB"}},
		"the record is damaged":           {answer: "0", record: "?", left: []string{"certlm.msc", "no certificate"}},
		"the trusted ones cannot be read": {answer: "0", record: certificate, broken: "trusted", left: []string{fingerprint, "certlm.msc"}},
	} {
		s, f, _ := setupTest(t)
		f.trusts, f.broken = test.trusts, test.broken
		t.Setenv(answerEnv, test.answer)
		if !test.noProgram {
			if err := find(s); err != nil {
				t.Fatal(err)
			}
		}
		if test.record != "" {
			record := filepath.Join(s.data, filepath.FromSlash(certificateRecord))
			if err := errors.Join(securedir.Ensure(filepath.Dir(record), securedir.Options{}),
				securedir.WriteFile(record, []byte(test.record), securedir.Options{})); err != nil {
				t.Fatal(err)
			}
		}
		for try := range 2 {
			if err := untrust(s); err != nil {
				t.Fatal(err)
			}
			left := mustFind(t, s).Left["Untrust"]
			if (left == "") != (test.left == nil) || slices.ContainsFunc(test.left, func(want string) bool { return !strings.Contains(left, want) }) {
				t.Errorf("%s, try %d: left %q, want %q", name, try, left, test.left)
			}
			if !strings.HasPrefix(test.record, certificate) {
				continue
			}
			if strings.Contains(strings.Join(test.left, ""), "too large") || strings.Contains(test.record, "KEY") {
				continue // a later try cannot know that
			}
			// The product removes its record, and the installer may ask again.
			if err := os.RemoveAll(filepath.Join(s.data, "trust")); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestWhatIsWrittenTwiceIsTheSame(t *testing.T) {
	if got, want := fingerprintOf([]byte("x")), httpserver.Fingerprint([]byte("x")); got != want {
		t.Errorf("fingerprintOf = %s, want %s", got, want)
	}
	s, _, _ := setupTest(t)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	if err = (truststore.Record{Dir: filepath.Join(s.data, "trust")}).Write([]*x509.Certificate{{Raw: der}}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.certificates(); !slices.Equal(got, []string{fingerprintOf(der)}) || err != nil {
		t.Errorf("certificate = %q, %v", got, err)
	}
}
