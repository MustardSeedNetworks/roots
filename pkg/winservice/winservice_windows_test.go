// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package winservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/servicestop"
	"github.com/MustardSeedNetworks/roots/internal/stopreason"
	"github.com/MustardSeedNetworks/roots/internal/windowstest"
	"github.com/MustardSeedNetworks/roots/pkg/redact"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

type handlerResult struct {
	states      []svc.State
	svcSpecific bool
	code        uint32
}

// drive runs the handler against fake SCM channels and returns the statuses
// it reported in order, plus what Execute returned.
func drive(t *testing.T, h handler, requests ...svc.Cmd) handlerResult {
	t.Helper()
	reqCh := make(chan svc.ChangeRequest, len(requests))
	for _, cmd := range requests {
		reqCh <- svc.ChangeRequest{Cmd: cmd}
	}
	statusCh := make(chan svc.Status, 16)
	var result handlerResult
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		result.svcSpecific, result.code = h.Execute(nil, reqCh, statusCh)
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("Execute did not return")
	}
	close(statusCh)
	for st := range statusCh {
		result.states = append(result.states, st.State)
	}
	return result
}

func running(run func(context.Context) error) handler {
	return handler{
		prepare: func() (func(context.Context) error, error) { return run, nil },
		refused: func(error) {},
		started: func() {},
		ended:   func(error) {},
		asked:   func() {},
	}
}

func untilCancelled(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

func TestHandlerStopCancelsRun(t *testing.T) {
	t.Parallel()
	cancelled := make(chan struct{})
	got := drive(t, running(func(ctx context.Context) error {
		<-ctx.Done()
		close(cancelled)
		return errors.New("shutdown went badly")
	}), svc.Stop)
	select {
	case <-cancelled:
	default:
		t.Error("stop did not cancel the run function's context")
	}
	want := []svc.State{svc.StartPending, svc.Running, svc.StopPending}
	if !slices.Equal(got.states, want) {
		t.Fatalf("states = %v, want %v", got.states, want)
	}
	if got.svcSpecific || got.code != 0 {
		t.Errorf("Execute = (%v, %d), want a clean stop (false, 0)", got.svcSpecific, got.code)
	}
}

func TestHandlerUnpromptedReturnIsAFailure(t *testing.T) {
	t.Parallel()
	for name, runErr := range map[string]error{"with an error": errors.New("port in use"), "nil": nil} {
		got := drive(t, running(func(context.Context) error { return runErr }))
		if !got.svcSpecific || got.code == 0 {
			t.Errorf("%s: Execute = (%v, %d), want a service-specific failure", name, got.svcSpecific, got.code)
		}
	}
}

func TestHandlerPrepareRefusalNeverReportsRunning(t *testing.T) {
	t.Parallel()
	var reported error
	refusal := errors.New("data directory is not private")
	got := drive(t, handler{
		prepare: func() (func(context.Context) error, error) { return nil, refusal },
		refused: func(err error) { reported = err },
		started: func() { t.Error("a refused start counts as one that succeeded") },
	})
	if !slices.Equal(got.states, []svc.State{svc.StartPending}) {
		t.Errorf("states = %v, want StartPending only", got.states)
	}
	if !got.svcSpecific || got.code == 0 {
		t.Errorf("Execute = (%v, %d), want a service-specific failure", got.svcSpecific, got.code)
	}
	if !errors.Is(reported, refusal) {
		t.Errorf("reported %v, want the refusal", reported)
	}
}

// A start that succeeds drops the reason of an earlier stop, so it has to come
// before the reason of the next one, however soon that is.
func TestHandlerSaysWhatToKeep(t *testing.T) {
	t.Parallel()
	gone := errors.New("port in use")
	for name, tt := range map[string]struct {
		run      func(context.Context) error
		requests []svc.Cmd
		want     []string
	}{
		"stops by itself": {func(context.Context) error { return gone }, nil, []string{"started", "ended: port in use"}},
		"is stopped":      {untilCancelled, []svc.Cmd{svc.Stop}, []string{"started", "asked"}},
		"shuts down":      {untilCancelled, []svc.Cmd{svc.Shutdown}, []string{"started", "asked"}},
	} {
		var got []string
		h := running(tt.run)
		h.started = func() { got = append(got, "started") }
		h.ended = func(err error) { got = append(got, "ended: "+err.Error()) }
		h.asked = func() { got = append(got, "asked") }
		drive(t, h, tt.requests...)
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

func TestKeepingAReasonNeedsAService(t *testing.T) {
	requireElevated(t)
	name := fmt.Sprintf("RootsWinserviceNoService%d", os.Getpid())
	if err := stopreason.Store(name, stopreason.Reason{At: time.Now(), Text: "x"}); !errors.Is(err, registry.ErrNotExist) {
		t.Errorf("Store() without a service = %v, want ErrNotExist", err)
	}
	if err := stopreason.Clear(name); err != nil {
		t.Errorf("Clear() without a service = %v", err)
	}
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+name, registry.QUERY_VALUE); err == nil {
		_ = key.Close()
		t.Error("Store() made a key for a service that is not registered")
	}
}

// The SCM restarts what stops with a failure code. What only an administrator can
// change ends without one, before and after the service ran.
func TestHandlerEndsForAnOperator(t *testing.T) {
	t.Parallel()
	cause := errors.New("a later version changed the data")
	for name, before := range map[string]bool{"prepare": true, "run": false} {
		for _, marked := range []bool{false, true} {
			err := cause
			if marked {
				err = fmt.Errorf("start: %w", NeedsOperator(cause))
			}
			var told []error
			tell := func(err error) { told = append(told, err) }
			h := running(func(context.Context) error { return err })
			h.ended = tell
			if before {
				h.prepare = func() (func(context.Context) error, error) { return nil, err }
				h.refused, h.ended = tell, nil
			}
			got := drive(t, h)
			if got.svcSpecific == marked || (got.code == 0) != marked {
				t.Errorf("%s: Execute = (%v, %d) for %v", name, got.svcSpecific, got.code, err)
			}
			if len(told) != 1 || !errors.Is(told[0], cause) {
				t.Errorf("%s: told %v, want the cause once", name, told)
			}
		}
	}
}

func TestHandlerAnswersInterrogate(t *testing.T) {
	t.Parallel()
	got := drive(t, running(untilCancelled), svc.Interrogate, svc.Shutdown)
	if len(got.states) != 4 {
		t.Fatalf("states = %v, want StartPending, Running, the interrogate reply and StopPending", got.states)
	}
}

func TestCommandLineQuotesPath(t *testing.T) {
	t.Parallel()
	got := commandLine(`C:\Program Files\Example\example.exe`, []string{"service", "run"})
	want := `"C:\Program Files\Example\example.exe" service run`
	if got != want {
		t.Errorf("commandLine = %s, want %s", got, want)
	}
}

func TestRecoveryActions(t *testing.T) {
	t.Parallel()
	restart := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: 5 * time.Second}
	tests := []struct {
		name string
		in   Recovery
		want []mgr.RecoveryAction
	}{
		{"zero is no recovery", Recovery{}, nil},
		{"no delay is no recovery", Recovery{MaxRestarts: 3}, nil},
		{"unlimited restarts", Recovery{RestartDelay: 5 * time.Second}, []mgr.RecoveryAction{restart}},
		{
			"two restarts then stay stopped",
			Recovery{RestartDelay: 5 * time.Second, MaxRestarts: 2},
			[]mgr.RecoveryAction{restart, restart, {Type: mgr.NoAction}},
		},
	}
	for _, tt := range tests {
		if got := recoveryActions(tt.in); !slices.Equal(got, tt.want) {
			t.Errorf("%s: recoveryActions = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestConfig(t *testing.T) {
	t.Parallel()
	auto := Service{Name: "Example"}.config(mgr.Config{})
	if auto.StartType != mgr.StartAutomatic || !auto.DelayedAutoStart || auto.ServiceStartName != "LocalSystem" {
		t.Errorf("automatic config = %+v", auto)
	}
	current := mgr.Config{
		ServiceType:      windows.SERVICE_WIN32_OWN_PROCESS,
		ErrorControl:     mgr.ErrorNormal,
		Dependencies:     []string{"Tcpip"},
		ServiceStartName: `NT SERVICE\Example`,
		DelayedAutoStart: true,
	}
	manual := Service{Name: "Example", StartType: StartManual, Account: `NT SERVICE\Example`}.config(current)
	if manual.ServiceType != current.ServiceType || manual.ErrorControl != current.ErrorControl ||
		!slices.Equal(manual.Dependencies, current.Dependencies) {
		t.Errorf("config dropped settings it does not own: %+v", manual)
	}
	if manual.StartType != mgr.StartManual || manual.DelayedAutoStart || manual.ServiceStartName != `NT SERVICE\Example` {
		t.Errorf("manual config = %+v", manual)
	}
}

func TestWithinIgnoresCase(t *testing.T) {
	t.Parallel()
	if !within(`C:\Program Files\Example`, `c:\program files\example\EXAMPLE.EXE`) {
		t.Error("within is case-sensitive; the Windows file system is not")
	}
	if within(`C:\Program Files\Example`, `D:\Program Files\Example\example.exe`) {
		t.Error("within accepted another volume")
	}
}

func TestWaitForState(t *testing.T) {
	t.Parallel()
	t.Run("reaches the wanted state", func(t *testing.T) {
		t.Parallel()
		calls := 0
		query := func() (svc.Status, error) {
			calls++
			if calls < 3 {
				return svc.Status{State: svc.StartPending}, nil
			}
			return svc.Status{State: svc.Running}, nil
		}
		if err := waitForState(query, Running, time.Minute); err != nil {
			t.Fatalf("waitForState = %v", err)
		}
	})
	t.Run("a stopped service failed to start", func(t *testing.T) {
		t.Parallel()
		query := func() (svc.Status, error) { return svc.Status{State: svc.Stopped}, nil }
		err := waitForState(query, Running, time.Minute)
		if err == nil || !strings.Contains(err.Error(), "stopped") {
			t.Fatalf("waitForState = %v, want a stopped error", err)
		}
	})
	t.Run("times out", func(t *testing.T) {
		t.Parallel()
		query := func() (svc.Status, error) { return svc.Status{State: svc.StartPending}, nil }
		err := waitForState(query, Running, time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("waitForState = %v, want a timeout", err)
		}
	})
}

func TestInstallRefusesBinaryOutsideInstallDir(t *testing.T) {
	t.Parallel()
	s := Service{Name: "RootsWinserviceNeverInstalled", InstallDir: t.TempDir()}
	if _, err := s.Install(); !errors.Is(err, ErrOutsideInstallDir) {
		t.Fatalf("Install() = %v, want ErrOutsideInstallDir", err)
	}
}

func TestRunFromConsoleIsNotAService(t *testing.T) {
	t.Parallel()
	err := Service{Name: "Example"}.Run(func() (func(context.Context) error, error) {
		return untilCancelled, nil
	})
	if !errors.Is(err, ErrNotService) {
		t.Fatalf("Run() = %v, want ErrNotService", err)
	}
}

const (
	helperNameEnv   = "WINSERVICE_TEST_NAME"
	helperRefuseEnv = "WINSERVICE_TEST_REFUSE"
	helperEndEnv    = "WINSERVICE_TEST_END"
	// helperRefuseWhileEnv is a folder: while it has a file refuseName, every start is
	// refused.
	helperRefuseWhileEnv = "WINSERVICE_TEST_REFUSE_WHILE"
	refuseName           = "refuse"
	helperCrash          = "crash"
	// helperPrepareMarked and helperRunMarked end the service before and after it
	// runs, for a reason that needs an operator.
	helperPrepareMarked = "prepare, needs an operator"
	helperRunMarked     = "run, needs an operator"
	// helperStartsEnv is the folder where startsName has a line for each start.
	helperStartsEnv = "WINSERVICE_TEST_STARTS"
	startsName      = "starts"
)

// TestServiceHelper is the service TestServiceLifecycle registers: the SCM
// runs this test binary with -test.run selecting it and the helper environment
// set. Run directly, it skips.
func TestServiceHelper(t *testing.T) {
	name := os.Getenv(helperNameEnv)
	if name == "" {
		t.Skip("run by the service control manager in TestServiceLifecycle")
	}
	err := Service{Name: name}.Run(func() (func(context.Context) error, error) {
		if refusedFor(os.Getenv(helperRefuseWhileEnv)) {
			return nil, errors.New("may pass")
		}
		if dir := os.Getenv(helperRefuseEnv); dir != "" {
			return nil, refusalOf(dir)
		}
		if err := countStart(os.Getenv(helperStartsEnv)); err != nil {
			return nil, err
		}
		switch why := os.Getenv(helperEndEnv); why {
		case "":
		case helperCrash:
			return func(context.Context) error { os.Exit(failureCode); return nil }, nil
		case helperPrepareMarked:
			return nil, NeedsOperator(errors.New(why))
		case helperRunMarked:
			return func(context.Context) error { return NeedsOperator(errors.New(why)) }, nil
		default:
			return func(context.Context) error { return errors.New(why) }, nil
		}
		return untilCancelled, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func refusedFor(dir string) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	_, err = root.Stat(refuseName)
	return err == nil
}

func countStart(dir string) error {
	if dir == "" {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := root.OpenFile(startsName, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString("started\n")
	return errors.Join(err, file.Close())
}

// refusalOf is what a service has against dir: against the link where it is one.
func refusalOf(dir string) error {
	if _, err := securedir.Canonical(dir, securedir.Options{}); errors.Is(err, securedir.ErrReparsePoint) {
		return err
	}
	return securedir.Verify(dir, securedir.Options{})
}

// accountsLink is a link to folder, straight below %ProgramData%, that the account of
// this test can change.
func accountsLink(t *testing.T, folder string) string {
	t.Helper()
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(programData, "roots-test-20261225101112")
	t.Cleanup(func() { _ = os.Remove(link) })
	for _, args := range [][]string{
		{"cmd", "/c", "mklink", "/J", link, folder},
		{"icacls", link, "/grant", "*" + user.User.Sid.String() + ":F", "/L"},
	} {
		if out, runErr := exec.CommandContext(t.Context(), args[0], args[1:]...).CombinedOutput(); runErr != nil {
			t.Fatalf("%v: %v: %s", args, runErr, out)
		}
	}
	return link
}

// nobodyElseWrites tries what would let an ordinary user change what is kept for
// the service, which our own commands show to administrators.
func nobodyElseWrites(t *testing.T, name string) {
	windowstest.AsAnotherUser(t, func() {
		for _, path := range []string{servicesKey + name, servicesKey + name + `\Parameters`} {
			key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
			if err != nil {
				t.Errorf("open %s for reading as an ordinary user: %v", path, err)
				continue
			}
			_ = key.Close()
			for what, access := range map[string]uint32{
				"set a value": registry.SET_VALUE, "add a key": registry.CREATE_SUB_KEY,
				"remove it": windows.DELETE, "change its rights": windows.WRITE_DAC, "own it": windows.WRITE_OWNER,
			} {
				if key, err = registry.OpenKey(registry.LOCAL_MACHINE, path, access); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
					t.Errorf("an ordinary user may %s, %s: %v", what, path, err)
				}
				if err == nil {
					_ = key.Close()
				}
			}
		}
	})
}

func requireElevated(t *testing.T) {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		if os.Getenv("CI") != "" {
			t.Fatal("CI must run this test, and its token is not elevated")
		}
		t.Skip("needs an elevated token to register a service")
	}
}

func TestServiceLifecycle(t *testing.T) {
	requireElevated(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("RootsWinserviceTest%d", os.Getpid())
	s := Service{
		Name:        name,
		DisplayName: name,
		Description: "pkg/winservice test service",
		Args:        []string{"-test.run=^TestServiceHelper$"},
		InstallDir:  filepath.Dir(exe),
		StartType:   StartManual,
		Recovery:    Recovery{RestartDelay: 5 * time.Second, MaxRestarts: 2, ResetPeriod: time.Minute},
		Environment: []string{helperNameEnv + "=" + name},
	}
	t.Cleanup(func() { _ = s.Uninstall() })

	mustState := func(want State) {
		t.Helper()
		got, err := s.Status()
		if err != nil || got != want {
			t.Fatalf("Status() = %s, %v; want %s", got, err, want)
		}
	}

	if created, err := s.Install(); err != nil || !created {
		t.Fatalf("first Install() = %v, %v; want created", created, err)
	}
	if created, err := s.Install(); err != nil || created {
		t.Fatalf("second Install() = %v, %v; want an update", created, err)
	}
	if env, err := InstalledEnvironment(name); err != nil || !slices.Equal(env, s.Environment) {
		t.Fatalf("InstalledEnvironment() = %q, %v; want %q", env, err, s.Environment)
	}
	mustState(Stopped)
	mustReason := func(want ...string) {
		t.Helper()
		got, err := s.StopReason()
		if err != nil || len(want) == 0 && got != "" {
			t.Fatalf("StopReason() = %q, %v; want %q", got, err, want)
		}
		for _, part := range want {
			if !strings.Contains(got, part) {
				t.Fatalf("StopReason() = %q, want it to have %q", got, part)
			}
		}
	}
	mustReason()
	if err = s.Start(); err != nil {
		t.Fatalf("Start() = %v", err)
	}
	mustState(Running)
	if err = s.Start(); err != nil {
		t.Fatalf("Start() on a running service = %v", err)
	}
	if err = s.Stop(); err != nil {
		t.Fatalf("Stop() = %v", err)
	}
	mustState(Stopped)

	refusing := s
	// The redactor takes these digits for a card number.
	open := filepath.Join(t.TempDir(), "config-20261225101112")
	if err = os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, grantErr := exec.CommandContext(t.Context(), "icacls", open, "/grant", "*S-1-1-0:F").CombinedOutput(); grantErr != nil {
		t.Fatalf("let everybody write to %s: %v: %s", open, grantErr, out)
	}
	// No recovery, so the SCM does not restart the refusal while this test
	// goes on; it also covers clearing recovery on an update.
	refusing.Recovery = Recovery{}
	// The advice for a link has several lines, commands to copy among them.
	for _, dir := range []string{open, accountsLink(t, open)} {
		refusal := refusalOf(dir)
		advice := securedir.RepairAdvice(refusal)
		if advice == "" || strings.Contains(advice, "\n") != (dir != open) {
			t.Fatalf("the refusal of %s is %v with the advice %q, want advice, and lines of it for the link", dir, refusal, advice)
		}
		if redact.String(advice) == advice {
			t.Fatalf("the redactor leaves %q alone, so this does not test the command", advice)
		}
		refusing.Environment = append(slices.Clone(s.Environment), helperRefuseEnv+"="+dir)
		if _, err = refusing.Install(); err != nil {
			t.Fatalf("Install() with a refusing environment = %v", err)
		}
		began := time.Now()
		if err = refusing.Start(); err == nil || !strings.Contains(err.Error(), "stopped while starting at ") ||
			!strings.Contains(err.Error(), advice) {
			t.Fatalf("Start() of a refusing service = %v, want a stopped-while-starting error with the advice", err)
		}
		if elapsed := time.Since(began); elapsed > StateTimeout/2 {
			t.Errorf("a refused start took %s to report", elapsed)
		}
		entry, logErr := exec.CommandContext(t.Context(), "wevtutil", "qe", "Application",
			"/q:*[System[Provider[@Name='"+name+"']]]", "/c:1", "/rd:true", "/f:text").CombinedOutput()
		shown := strings.ReplaceAll(string(entry), "\r\n", "\n")
		if logErr != nil || !strings.Contains(shown, name+" refused to start: ") || !strings.Contains(shown, advice) {
			t.Errorf("the event log has %q (%v), want the refusal and %q", entry, logErr, advice)
		}
		mustReason("refused to start: ", advice, ", exit code 1: ")
	}
	t.Run("an ordinary user cannot change the reason", func(t *testing.T) { nobodyElseWrites(t, name) })

	ending := refusing
	ending.Environment = append(slices.Clone(s.Environment), helperEndEnv+"=port in use, password=hunter2")
	if _, err = ending.Install(); err != nil {
		t.Fatalf("Install() with an ending environment = %v", err)
	}
	if err = ending.Start(); err != nil && !strings.Contains(err.Error(), "stopped by itself: port in use") {
		t.Fatalf("Start() of a service that ends = %v", err)
	}
	if err = s.withService(func(h *mgr.Service) error { return waitForState(h.Query, Stopped, StateTimeout) }); err != nil {
		t.Fatal(err)
	}
	mustReason("stopped by itself: port in use, password=" + redact.Placeholder)

	// A crash leaves no reason, and the one of an earlier stop is not its own.
	ending.Environment = append(slices.Clone(s.Environment), helperEndEnv+"="+helperCrash)
	if _, err = ending.Install(); err != nil {
		t.Fatalf("Install() with a crashing environment = %v", err)
	}
	if err = ending.Start(); err != nil && !errors.Is(err, errStoppedStarting) {
		t.Fatalf("Start() of a service that crashes = %v", err)
	}
	if err = s.withService(func(h *mgr.Service) error { return waitForState(h.Query, Stopped, StateTimeout) }); err != nil {
		t.Fatal(err)
	}
	if err = stopreason.Store(name, stopreason.Reason{At: time.Now(), Code: failureCode, Text: "x"}); err != nil {
		t.Fatal(err)
	}
	mustReason()

	ending.Environment = s.Environment
	if _, err = ending.Install(); err != nil {
		t.Fatalf("Install() with a good environment = %v", err)
	}
	if err = s.Start(); err != nil {
		t.Fatalf("Start() after a failure = %v", err)
	}
	mustReason()
	if kept, readErr := stopreason.Read(name); readErr != nil || kept != (stopreason.Reason{}) {
		t.Fatalf("a good start left %+v, %v", kept, readErr)
	}
	if err = s.Stop(); err != nil {
		t.Fatalf("Stop() after a failure = %v", err)
	}
	mustReason()
	if err = stopreason.Store(name, stopreason.Reason{At: time.Now(), Code: failureCode, Text: "x"}); err != nil {
		t.Fatal(err)
	}
	mustReason() // Another stop than the one that was asked for.
	if err = stopreason.Store(name, stopreason.Reason{At: time.Now(), Text: "x"}); err != nil {
		t.Fatal(err)
	}
	mustReason("x")

	if err = s.Uninstall(); err != nil {
		t.Fatalf("Uninstall() = %v", err)
	}
	if _, err = s.Status(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Status() after Uninstall = %v, want ErrNotInstalled", err)
	}
	if kept, readErr := stopreason.Read(name); readErr != nil || kept != (stopreason.Reason{}) {
		t.Fatalf("Uninstall() left the reason of a stop: %+v, %v", kept, readErr)
	}
	if env, err := InstalledEnvironment(name); err != nil || env != nil {
		t.Fatalf("InstalledEnvironment() after Uninstall = %q, %v; want none", env, err)
	}
	// A registration that is only marked for deletion refuses a new one, so
	// an install straight after an uninstall proves the removal finished.
	if created, err := s.Install(); err != nil || !created {
		t.Fatalf("Install() after Uninstall = %v, %v; want a fresh registration", created, err)
	}
	// An update that was cut off keeps settings for it. What is installed next has its own.
	if err = keptsettings.Point(name, filepath.Join(t.TempDir(), ".widget-update-1")); err != nil {
		t.Fatal(err)
	}
	if err = s.Uninstall(); err != nil {
		t.Fatalf("second Uninstall() = %v", err)
	}
	if folder, err := keptsettings.Folder(name); err != nil || folder != "" {
		t.Fatalf("Uninstall() left the record of an update in %q, %v", folder, err)
	}
	// The cut can have been where the service was not registered.
	if err = keptsettings.Point(name, filepath.Join(t.TempDir(), ".widget-update-1")); err != nil {
		t.Fatal(err)
	}
	if err = s.Uninstall(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Uninstall() without a service = %v, want ErrNotInstalled", err)
	}
	if folder, err := keptsettings.Folder(name); err != nil || folder != "" {
		t.Fatalf("Uninstall() without a service left the record in %q, %v", folder, err)
	}
}

// With the real SCM: what needs an operator stays stopped with one event, and what
// may pass is started again.
func TestWhatNeedsAnOperatorIsNotRestarted(t *testing.T) {
	requireElevated(t)
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		t.Fatal(err)
	}
	const delay, restarts = time.Second, 2
	for i, tc := range []struct {
		how            string
		starts, events int
		reason         string
	}{
		{helperPrepareMarked, 1, 1, ": refused to start, and stays stopped: " + helperPrepareMarked},
		{helperRunMarked, 1, 1, ": stopped by itself, and stays stopped: " + helperRunMarked},
		{"may pass", 1 + restarts, 0, ", exit code 1: stopped by itself: may pass"},
	} {
		t.Run(tc.how, func(t *testing.T) {
			name := fmt.Sprintf("RootsWinserviceEnds%d-%d", os.Getpid(), i)
			dir := t.TempDir()
			s := Service{
				Name: name, DisplayName: name, Args: []string{"-test.run=^TestServiceHelper$"},
				InstallDir: filepath.Dir(exe), StartType: StartManual,
				Recovery: Recovery{RestartDelay: delay, MaxRestarts: restarts, ResetPeriod: time.Hour},
				Environment: []string{
					helperNameEnv + "=" + name, helperEndEnv + "=" + tc.how, helperStartsEnv + "=" + dir,
				},
			}
			t.Cleanup(func() { _ = s.Uninstall() })
			if _, err := s.Install(); err != nil {
				t.Fatal(err)
			}
			count := func() int {
				lines, _ := os.ReadFile(filepath.Join(dir, startsName))
				return strings.Count(string(lines), "started")
			}
			_ = s.Start() // it may see the service stop
			for deadline := time.Now().Add(StateTimeout); count() < tc.starts && time.Now().Before(deadline); {
				time.Sleep(pollInterval)
			}
			time.Sleep(5 * delay) // a restart too many would come now
			if got := count(); got != tc.starts {
				t.Errorf("it was started %d times, want %d", got, tc.starts)
			}
			if state, err := s.Status(); err != nil || state != Stopped {
				t.Errorf("Status() = %s, %v; want it stopped", state, err)
			}
			entries, err := exec.CommandContext(t.Context(), "wevtutil", "qe", "Application",
				"/q:*[System[Provider[@Name='"+name+"']]]", "/f:text").CombinedOutput()
			if got := strings.Count(string(entries), "stays stopped: "+tc.how); err != nil || got != tc.events {
				t.Errorf("%d events (%v), want %d: %s", got, err, tc.events, entries)
			}
			wantReason := func(when, want string) {
				t.Helper()
				if got, err := s.StopReason(); err != nil || want == "" && got != "" || !strings.HasSuffix(got, want) {
					t.Errorf("%s: StopReason() = %q, %v; want %q", when, got, err, want)
				}
			}
			wantReason("after its end", tc.reason)

			s.Environment = []string{helperNameEnv + "=" + name}
			if _, err := s.Install(); err != nil {
				t.Fatal(err)
			}
			if err := s.Start(); err != nil {
				t.Fatal(err)
			}
			wantReason("while it runs", "")
			// As if the good start had not been able to remove it.
			if err := stopreason.Store(name, stopreason.Reason{At: time.Now(), Text: "of an earlier stop"}); err != nil {
				t.Fatal(err)
			}
			if err := s.Stop(); err != nil {
				t.Fatal(err)
			}
			wantReason("after a stop that was asked for", "")
		})
	}
}

// With the real SCM: the restart that Windows plans after a refused start comes after
// the next start and the next stop too. Stop and Uninstall outlast it, whenever they
// are called.
func TestAPlannedRestartDoesNotOutlastAStop(t *testing.T) {
	requireElevated(t)
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		t.Fatal(err)
	}
	const delay = 2 * time.Second
	for i, tc := range []struct {
		name  string
		start bool          // by hand, which works
		after time.Duration // the refused start
	}{
		{"stopped before it comes", true, 0},
		{"stopped when it comes", true, delay - pollInterval},
		{"stopped after it came", true, delay + pollInterval},
		{"not started", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := fmt.Sprintf("RootsWinservicePlanned%d-%d", os.Getpid(), i)
			dir := t.TempDir()
			refuse := filepath.Join(dir, refuseName)
			s := Service{
				Name: name, DisplayName: name, Args: []string{"-test.run=^TestServiceHelper$"},
				InstallDir: filepath.Dir(exe), StartType: StartManual,
				Recovery:    Recovery{RestartDelay: delay, MaxRestarts: 5, ResetPeriod: time.Hour},
				Environment: []string{helperNameEnv + "=" + name, helperRefuseWhileEnv + "=" + dir},
			}
			t.Cleanup(func() { _ = s.Uninstall() })
			if _, err := s.Install(); err != nil {
				t.Fatal(err)
			}
			plan := func() {
				t.Helper()
				if err := os.WriteFile(refuse, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := s.Start(); err == nil {
					t.Fatal("the start was not refused")
				}
				refused := time.Now()
				if err := os.Remove(refuse); err != nil {
					t.Fatal(err)
				}
				if tc.start {
					if err := s.Start(); err != nil {
						t.Fatal(err)
					}
				}
				time.Sleep(time.Until(refused.Add(tc.after)))
			}

			plan()
			if err := s.Stop(); err != nil {
				t.Fatalf("Stop() = %v", err)
			}
			for until := time.Now().Add(2 * delay); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
				if state, err := s.Status(); err != nil || state != Stopped {
					t.Fatalf("after Stop() the service is %s, %v", state, err)
				}
			}
			plan()
			if err := s.Uninstall(); err != nil {
				t.Fatalf("Uninstall() = %v", err)
			}
		})
	}
}

func TestTheStatusOfAServiceThatAnUpgradeHasDisabled(t *testing.T) {
	requireElevated(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("RootsWinserviceHeld%d", os.Getpid())
	s := Service{Name: name, DisplayName: name, Args: []string{"-test.run=^TestServiceHelper$"},
		InstallDir: filepath.Dir(exe), StartType: StartManual, Environment: []string{helperNameEnv + "=" + name}}
	t.Cleanup(func() { _ = s.Uninstall() })
	if _, err = s.Install(); err != nil {
		t.Fatal(err)
	}
	do := func(what func(*mgr.Service) error) {
		t.Helper()
		if err := s.withService(what); err != nil {
			t.Fatal(err)
		}
	}
	for installer, want := range map[bool]string{
		false: "run the update again, or the installer if that does not help", true: "it was cut off: run the installer again",
	} {
		do(func(h *mgr.Service) error { _, err := servicestop.Disable(h, installer); return err })
		if got, err := s.StopReason(); err != nil || !strings.HasSuffix(got, want) {
			t.Errorf("disabled by an upgrade, the installer's %t: %q, %v", installer, got, err)
		}
		do(func(h *mgr.Service) error { return servicestop.Release(t.Context(), h, time.Minute) })
	}
	// A record that cannot be read is said, and does not take the rest of the status along.
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, `SOFTWARE\MustardSeedNetworks\ServiceHeldOff`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(key.SetBinaryValue(name, []byte("{")), key.Close()); err != nil {
		t.Fatal(err)
	}
	if got, err := s.StopReason(); err != nil || !strings.HasPrefix(got, "Whether an upgrade has disabled the service is not known") {
		t.Errorf("with a damaged record: %q, %v", got, err)
	}
	if err = keptsettings.DropHeldOff(name); err != nil {
		t.Fatal(err)
	}
	if got, err := s.StopReason(); err != nil || got != "" {
		t.Errorf("released: %q, %v", got, err)
	}
	do(func(h *mgr.Service) error {
		config, err := h.Config()
		if err == nil && config.StartType != mgr.StartManual {
			err = fmt.Errorf("start type %d", config.StartType)
		}
		return err
	})
}

// Settings that are there and cannot be read are an error that says where they
// are, since the service may work on another directory than the default one.
func TestInstalledEnvironmentThatCannotBeRead(t *testing.T) {
	requireElevated(t)
	name := fmt.Sprintf("RootsWinserviceSettings%d", os.Getpid())
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, servicesKey+name, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.DeleteKey(registry.LOCAL_MACHINE, servicesKey+name) })
	if err = errors.Join(key.SetStringValue("Environment", `WIDGET_DATA_DIR=D:\Widget`), key.Close()); err != nil {
		t.Fatal(err)
	}
	env, err := InstalledEnvironment(name)
	if !errors.Is(err, registry.ErrUnexpectedType) || env != nil || !strings.Contains(err.Error(), `Services\`+name) {
		t.Errorf("InstalledEnvironment() = %q, %v; want an error that names the key", env, err)
	}
}

func TestUninstallForgetsTheStartOfAServiceThatIsGone(t *testing.T) {
	requireElevated(t)
	s := Service{Name: fmt.Sprintf("RootsWinserviceGone%d", os.Getpid())}
	if err := errors.Join(keptsettings.MarkDataChanged(s.Name), keptsettings.SaySign(s.Name, []byte("{}"))); err != nil {
		t.Fatal(err)
	}
	if err := s.Uninstall(); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("Uninstall() = %v, want %v", err, ErrNotInstalled)
	}
	changed, changedErr := keptsettings.DataChanged(s.Name)
	sign, signErr := keptsettings.SaidSign(s.Name)
	if changed || sign != nil || changedErr != nil || signErr != nil {
		t.Errorf("left behind: data changed %t (%v), sign %q (%v)", changed, changedErr, sign, signErr)
	}
}
