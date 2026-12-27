// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package update

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
)

// fakeHandle is a service that moves to the state a control or start asks for.
type fakeHandle struct {
	state  svc.State
	stops  int
	starts int
	env    []string
	// ranWith is the environment the service last started with.
	ranWith []string
	// ended is the exit code of a service that is stopped.
	ended     uint32
	startType uint32
	// restarts is after how long Windows starts it again once it has failed.
	restarts time.Duration
	// was is the start type of a service that an upgrade has disabled.
	was *uint32
}

func (f *fakeHandle) Config() (mgr.Config, error) { return mgr.Config{StartType: f.startType}, nil }

func (f *fakeHandle) Query() (svc.Status, error) {
	return svc.Status{State: f.state, Win32ExitCode: f.ended}, nil
}

func (f *fakeHandle) Control(c svc.Cmd) (svc.Status, error) {
	if c == svc.Stop {
		f.stops++
		f.state = svc.Stopped
	}
	return svc.Status{State: f.state}, nil
}

func (f *fakeHandle) RecoveryActions() ([]mgr.RecoveryAction, error) {
	if f.restarts == 0 {
		return nil, nil
	}
	return []mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: f.restarts}}, nil
}

func (f *fakeHandle) Start(...string) error {
	if f.startType == mgr.StartDisabled {
		return windows.ERROR_SERVICE_DISABLED
	}
	f.starts++
	f.ranWith = f.env
	f.state = svc.Running
	return nil
}

func controllerFor(h *fakeHandle) *scmService {
	return &scmService{name: "Product", open: func() (serviceHandle, func(), error) {
		if h == nil {
			return nil, nil, nil
		}
		return h, func() {}, nil
	},
		readEnvironment:  func() ([]string, error) { return h.env, nil },
		writeEnvironment: func(env []string) error { h.env = env; return nil },
		disable: func(serviceHandle) (bool, error) {
			was := h.startType
			h.was, h.startType = &was, mgr.StartDisabled
			return true, nil
		},
		release: func(context.Context, serviceHandle, time.Duration) error {
			if h.was != nil {
				h.startType, h.was = *h.was, nil
			}
			return nil
		},
		held: func(serviceHandle) (bool, error) { return h.was != nil, nil },
		say:  func(string) {},
	}
}

func TestWindowsServiceStopsAndRestartsARunningService(t *testing.T) {
	h := &fakeHandle{state: svc.Running}
	c := controllerFor(h)
	ctx := context.Background()
	if err := c.Stop(ctx); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if h.stops != 1 || h.state != svc.Stopped {
		t.Fatalf("after Stop: stops %d, state %d", h.stops, h.state)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start = %v", err)
	}
	if h.starts != 1 || h.state != svc.Running {
		t.Fatalf("after Start: starts %d, state %d", h.starts, h.state)
	}
}

// The last stop waits for a restart that is planned for much later, and disables nothing.
func TestWindowsServiceStopsForGood(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &fakeHandle{state: svc.Stopped, startType: mgr.StartAutomatic, ended: uint32(windows.ERROR_PROCESS_ABORTED), restarts: 5 * time.Minute}
		began := time.Now()
		if err := controllerFor(h).StopForGood(t.Context()); err != nil || time.Since(began) < h.restarts || h.was != nil {
			t.Errorf("StopForGood = %v after %s, disabled: %v", err, time.Since(began), h.was != nil)
		}
	})
}

func TestWindowsServiceDown(t *testing.T) {
	for name, tc := range map[string]struct {
		handle fakeHandle
		want   bool
	}{
		"runs":                      {handle: fakeHandle{state: svc.Running, startType: mgr.StartAutomatic}},
		"stopped by hand":           {handle: fakeHandle{state: svc.Stopped, startType: mgr.StartAutomatic}, want: true},
		"ended with an error":       {handle: fakeHandle{state: svc.Stopped, startType: mgr.StartAutomatic, ended: uint32(windows.ERROR_PROCESS_ABORTED)}},
		"Windows is still to start": {handle: fakeHandle{state: svc.Stopped, startType: mgr.StartAutomatic, ended: uint32(windows.ERROR_SERVICE_NEVER_STARTED)}},
		"only ever by hand":         {handle: fakeHandle{state: svc.Stopped, startType: mgr.StartManual, ended: uint32(windows.ERROR_SERVICE_NEVER_STARTED)}, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := controllerFor(&tc.handle).Down(); got != tc.want || err != nil {
				t.Errorf("Down = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
	if down, err := controllerFor(nil).Down(); down || err != nil {
		t.Errorf("without a service: %v, %v", down, err)
	}
}

// After a failed upgrade Windows has only a service that has never started, as before the
// first start of the computer. Nobody asked for this run, so it must leave it alone.
func TestAnAutomaticRunLeavesAServiceStoppedThatAFailedUpgradePutBack(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an administrator")
	}
	h := &fakeHandle{state: svc.Stopped, startType: mgr.StartAutomatic, ended: uint32(windows.ERROR_SERVICE_NEVER_STARTED)}
	c := controllerFor(h)
	u := &Updater{Method: windowsMethod{service: c}}
	if err := u.checkStopped(t.Context()); err != nil {
		t.Fatalf("before its first start: %v", err)
	}
	t.Cleanup(func() {
		if err := keptsettings.DropStopped(c.name); err != nil {
			t.Error(err)
		}
	})
	if err := keptsettings.LeaveStopped(c.name); err != nil {
		t.Fatal(err)
	}
	if err := u.checkStopped(t.Context()); !errors.Is(err, ErrServiceStopped) {
		t.Errorf("checkStopped = %v, want the service left alone", err)
	}
}

func TestWindowsServiceThatIsDisabled(t *testing.T) {
	c := controllerFor(&fakeHandle{state: svc.Running, startType: mgr.StartDisabled})
	_, err := c.Down()
	for _, err := range []error{err, c.Start(t.Context())} {
		if !errors.Is(err, ErrServiceDisabled) || !strings.Contains(err.Error(), "`sc.exe config Product start= auto`") {
			t.Errorf("a disabled service: %v", err)
		}
	}
}

// Windows would start this one in the middle of the update. The next run, after a cut,
// is another process and has only what the computer kept.
func TestWindowsServiceIsDisabledBeforeALateRestart(t *testing.T) {
	for _, start := range []uint32{mgr.StartAutomatic, mgr.StartManual} {
		h := &fakeHandle{state: svc.Stopped, ended: uint32(windows.ERROR_PROCESS_ABORTED), startType: start, restarts: 10 * time.Minute}
		c := controllerFor(h)
		var said string
		c.Say(func(line string) { said += line })
		if err := c.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if h.startType != mgr.StartDisabled || !strings.Contains(said, "in up to 601 s") {
			t.Errorf("start type %d, said %q", h.startType, said)
		}
		next := controllerFor(h)
		if held, err := next.HeldOff(); !held || err != nil {
			t.Errorf("HeldOff = %t, %v", held, err)
		}
		if down, err := next.Down(); down || err != nil {
			t.Errorf("Down = %t, %v; want a service that should run", down, err)
		}
		if err := next.Start(t.Context()); err != nil || h.startType != start || h.state != svc.Running {
			t.Errorf("Start = %v, start type %d, state %d", err, h.startType, h.state)
		}
	}
}

func TestWindowsServiceStartsAStoppedService(t *testing.T) {
	h := &fakeHandle{state: svc.Stopped}
	c := controllerFor(h)
	ctx := context.Background()
	if err := c.Stop(ctx); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start = %v", err)
	}
	if h.stops != 0 || h.starts != 1 {
		t.Fatalf("stops %d, starts %d; want one start", h.stops, h.starts)
	}
}

func TestWindowsServiceNotInstalledIsANoOp(t *testing.T) {
	c := controllerFor(nil)
	ctx := context.Background()
	if c.Installed() {
		t.Fatal("Installed = true for a missing service")
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start = %v", err)
	}
}

// A package that registers the service again drops the settings the operator
// gave it, and starts it without them.
func TestWindowsServiceKeepsItsEnvironmentAcrossAReinstall(t *testing.T) {
	want := []string{"WIDGET_ADDR=0.0.0.0:8443", "WIDGET_DATA_DIR=D:\\Widget"}
	for _, initial := range []svc.State{svc.Running, svc.Stopped} {
		h := &fakeHandle{state: initial, env: want}
		c := controllerFor(h)
		// The second pass is the previous version going back after a failure.
		for range 2 {
			if err := c.Stop(t.Context()); err != nil {
				t.Fatalf("Stop = %v", err)
			}
			h.state, h.env, h.ranWith = svc.Running, nil, nil
			if err := c.Start(t.Context()); err != nil {
				t.Fatalf("Start = %v", err)
			}
			if !slices.Equal(h.env, want) || !slices.Equal(h.ranWith, want) || h.state != svc.Running {
				t.Fatalf("environment %q, running with %q, state %d; want %q", h.env, h.ranWith, h.state, want)
			}
		}
	}
}

func TestWindowsServiceIsNotRestartedWhenItsEnvironmentWasKept(t *testing.T) {
	h := &fakeHandle{state: svc.Running, env: []string{"WIDGET_ADDR=0.0.0.0:8443"}}
	c := controllerFor(h)
	if err := c.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.state = svc.Running
	stops := h.stops
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h.stops != stops {
		t.Fatal("the service was stopped again with nothing to restore")
	}
}

// A run that was cut short left the service stopped. The process that settles
// it did not stop it, and has to start it all the same.
func TestWindowsServiceStartsWhatAnEarlierRunStopped(t *testing.T) {
	h := &fakeHandle{state: svc.Stopped}
	c := controllerFor(h)
	// The MSI's method is the one that most installs have.
	msiMethod{windowsMethod: windowsMethod{service: c}}.ResumeService(nil)
	if err := c.Stop(t.Context()); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if err := c.Start(t.Context()); err != nil {
		t.Fatalf("Start = %v", err)
	}
	if h.starts != 1 || h.state != svc.Running {
		t.Fatalf("after Start: starts %d, state %d", h.starts, h.state)
	}
}

// Between two packages of an update that was cut off there is no service. Waiting for
// one that cannot answer would only use up the time.
func TestWindowsServiceThatWasStoppedAndIsGone(t *testing.T) {
	c := controllerFor(nil)
	c.readEnvironment = func() ([]string, error) { return nil, nil }
	c.Resume(nil)
	if err := c.Stop(t.Context()); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if err := c.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "not installed any more") {
		t.Errorf("Start = %v", err)
	}
}

// registryService is a service whose settings are really in the registry, under
// a name no service has.
func registryService(t *testing.T, h *fakeHandle) (service *scmService, drop func()) {
	t.Helper()
	name := "roots-update-test-" + rand.Text()
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, servicesKey+name, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = key.Close()
		_ = registry.DeleteKey(registry.LOCAL_MACHINE, servicesKey+name)
	})
	service = controllerFor(h)
	service.readEnvironment = func() ([]string, error) { return readEnvironment(name) }
	service.writeEnvironment = func(env []string) error { return writeEnvironment(name, env) }
	return service, func() {
		if err := key.DeleteValue("Environment"); err != nil {
			t.Fatal(err)
		}
	}
}

// The process that settles an update cut off in its reinstall finds a service
// without the operator's environment, and only what the first process saved.
// Other users of the host cannot read that.
func TestWindowsServiceEnvironmentOutlivesTheProcess(t *testing.T) {
	want := []string{
		"WIDGET_ADDR=0.0.0.0:8443", `WIDGET_KEY=a "b" {c}`, "WIDGET_LONG=" + strings.Repeat("<", 30000),
	}
	h := &fakeHandle{state: svc.Running}
	service, drop := registryService(t, h)
	if err := service.writeEnvironment(want); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "attempt")
	updater := func(s *scmService) *Updater {
		return &Updater{DataDirTrust: testDataDirTrust(t), Method: msiMethod{windowsMethod: windowsMethod{service: s}}}
	}
	if err := makePrivateDir(dir, testDataDirTrust(t)); err != nil {
		t.Fatal(err)
	}
	if err := service.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := updater(service).saveService(dir); err != nil {
		t.Fatal(err)
	}
	drop()
	assertOnlyTrusted(t, filepath.Join(dir, serviceName))

	next := controllerFor(h)
	next.readEnvironment, next.writeEnvironment = service.readEnvironment, service.writeEnvironment
	updater(next).resumeService(t.Context(), slog.New(slog.DiscardHandler), dir)
	if err := next.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err := service.readEnvironment(); err != nil || !slices.Equal(got, want) || h.state != svc.Running {
		t.Fatalf("the service has %q (%v), state %d; want %q and running", got, err, h.state, want)
	}
}

// assertOnlyTrusted fails when path grants anything to an account other than
// SYSTEM, Administrators and the test's own.
func assertOnlyTrusted(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("the access list of %s = %v, %v", path, dacl, err)
	}
	trusted := append([]string{"S-1-5-18", "S-1-5-32-544"}, testDataDirTrust(t).ExtraTrustedSIDs...)
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err = windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String(); !slices.Contains(trusted, sid) {
			t.Fatalf("%s can use %s: %s", sid, path, sd)
		}
	}
	if dacl.AceCount == 0 {
		t.Fatalf("nobody can use %s", path)
	}
}

func TestWindowsServiceKeepsAnEnvironmentSetSinceTheCut(t *testing.T) {
	since := []string{"WIDGET_ADDR=127.0.0.1:9443"}
	h := &fakeHandle{state: svc.Stopped, env: since}
	c := controllerFor(h)
	c.Resume([]string{"WIDGET_ADDR=0.0.0.0:8443"})
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.ranWith, since) || !slices.Equal(c.Environment(), since) {
		t.Fatalf("running with %q, saved %q; want %q", h.ranWith, c.Environment(), since)
	}
}

// The service, which is SYSTEM or an account the product trusts, has to be able to take
// the mark, and nobody else may.
func TestTheMarkIsOnlyForTheServiceAndAdministrators(t *testing.T) {
	_, dataDir := holdFixture(t)
	u := &Updater{Product: Product{Name: "widget"}, DataDir: dataDir}
	if err := u.writeMark("1.3.0"); err != nil {
		t.Fatal(err)
	}
	assertOnlyTrusted(t, filepath.Join(dataDir, unansweredName))
}
