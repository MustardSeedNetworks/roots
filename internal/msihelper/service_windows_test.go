// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/servicestop"
)

// modeEnv is in the environment of the services that these tests register, which run
// this test program.
const modeEnv = "MSIHELPER_TEST_SERVICE"

func TestServiceHelper(t *testing.T) {
	mode := os.Getenv(modeEnv)
	if mode == "" {
		t.Skip("runs as the service of the other tests")
	}
	if mode == "waits" {
		time.Sleep(time.Minute)
		return
	}
	if err := svc.Run("", testService(mode)); err != nil {
		t.Error(err)
	}
}

// testService runs until it is stopped, or for good when it is called "hangs".
type testService string

func (s testService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	if marker, once := strings.CutPrefix(string(s), "starts once:"); once {
		status <- svc.Status{State: svc.StartPending}
		time.Sleep(time.Second)
		if os.Mkdir(marker, 0o700) != nil {
			return true, 5 // it did start before, and refuses now
		}
	}
	if s == "starts slowly" {
		status <- svc.Status{State: svc.StartPending}
		time.Sleep(3 * time.Second)
	}
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop}
	for request := range requests {
		switch {
		case request.Cmd == svc.Interrogate:
			status <- request.CurrentStatus
		case request.Cmd == svc.Stop && s != "hangs":
			return false, 0
		}
	}
	return false, 0
}

// register makes the service as a package does. It keeps no handle, because Windows
// removes a service only after the last one is closed.
func register(t *testing.T, name string, start startType) {
	t.Helper()
	manager, err := mgr.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.Disconnect() }()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// One that was just removed can be there a moment longer.
	for deadline := time.Now().Add(endTimeout); ; time.Sleep(100 * time.Millisecond) {
		service, err := manager.CreateService(name, exe, mgr.Config{StartType: uint32(start)}, "-test.run=^TestServiceHelper$")
		if err == nil {
			_ = service.Close()
			return
		}
		if !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) || time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

func setOperators(t *testing.T, name, mode string) {
	t.Helper()
	restart := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: time.Second}
	reboot := mgr.RecoveryAction{Type: mgr.ComputerReboot, Delay: time.Hour}
	if err := allowShutdown(true); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := allowShutdown(false); err != nil { // the steps have to do it themselves
			t.Error(err)
		}
	}()
	onHost(t, name, func(h windowsHost) error {
		return h.svc.SetRecoveryActions([]mgr.RecoveryAction{restart, restart, reboot}, 77)
	})
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+name, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	if err = errors.Join(
		key.SetStringsValue(environment, []string{modeEnv + "=" + mode, "DATA=D:"}),
		key.SetExpandStringValue("RebootMessage", "%COMPUTERNAME% restarts"),
	); err != nil {
		t.Fatal(err)
	}
}

// serviceTest is an older version's service that runs, and is gone after the test.
func serviceTest(t *testing.T, mode string, start startType) (name string, before *serviceState) {
	t.Helper()
	trustedDir(t) // needs the same rights
	name = fmt.Sprintf("RootsMsihelper%d-%s", os.Getpid(), filepath.Base(t.Name()))
	register(t, name, startAuto)
	t.Cleanup(func() {
		onHost(t, name, windowsHost.stop)
		remove(t, name)
		if err := keptsettings.DropNoted(name); err != nil {
			t.Error(err)
		}
	})
	setOperators(t, name, mode)
	onHost(t, name, windowsHost.start)
	// A service can run and be manual or disabled, and have a delay noted all the same.
	onHost(t, name, func(h windowsHost) error { return h.setStart(start, true) })
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+name, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	if err = key.SetDWordValue(delayedStart, 1); err != nil {
		t.Fatal(err)
	}
	return name, stateOf(t, name)
}

func onHost(t *testing.T, name string, do func(windowsHost) error) {
	t.Helper()
	if err := withHost(name, func(h host) error { return do(h.(windowsHost)) }); err != nil {
		t.Fatal(err)
	}
}

func runStep(t *testing.T, name string, do func(host, io.Writer) error) {
	t.Helper()
	onHost(t, name, func(h windowsHost) error { return do(h, t.Output()) })
}

func remove(t *testing.T, name string) {
	t.Helper()
	onHost(t, name, func(h windowsHost) error { return h.svc.Delete() })
}

func stateOf(t *testing.T, name string) (state *serviceState) {
	t.Helper()
	onHost(t, name, func(h windowsHost) (err error) { state, err = h.service(); return err })
	return state
}

func same(a, b *serviceState) bool {
	return a.Settings.equal(b.Settings) && a.Start == b.Start && a.Running == b.Running
}

func noNotes(t *testing.T, name string) {
	t.Helper()
	if data, err := keptsettings.Noted(name); data != nil || err != nil {
		t.Errorf("notes stayed: %d bytes, %v", len(data), err)
	}
}

// starts are how the operator's service starts, each with a delay noted.
var starts = map[string]startType{"automatic": startAuto, "manual": 3, "disabled": startDisabled}

func TestAGoodUpgradeOfARealService(t *testing.T) {
	for name, start := range starts {
		t.Run(name, func(t *testing.T) { testGoodUpgrade(t, start) })
	}
}

func testGoodUpgrade(t *testing.T, start startType) {
	name, before := serviceTest(t, "runs", start)
	runStep(t, name, keep)
	if stateOf(t, name).Running {
		t.Error("keep left the service running")
	}
	remove(t, name)
	register(t, name, startAuto)
	runStep(t, name, write)
	onHost(t, name, func(h windowsHost) error {
		actions, err := h.svc.RecoveryActions()
		if err != nil || len(actions) != 3 || actions[0].Delay != time.Second || actions[2].Type != mgr.ComputerReboot {
			t.Errorf("the service manager's recovery actions = %+v, %v", actions, err)
		}
		if period, err := h.svc.ResetPeriod(); period != 77 || err != nil {
			t.Errorf("the service manager's reset period = %d, %v", period, err)
		}
		return nil
	})
	onHost(t, name, windowsHost.start)
	runStep(t, name, settle)
	runStep(t, name, settle)
	if after := stateOf(t, name); !same(before, after) {
		t.Errorf("before %+v\nafter %+v", before, after)
	}
	runStep(t, name, forget)
	runStep(t, name, forget)
	noNotes(t, name)
}

func TestAFailedUpgradeOfARealService(t *testing.T) {
	for name, start := range starts {
		t.Run(name, func(t *testing.T) { testFailedUpgrade(t, start) })
	}
}

func testFailedUpgrade(t *testing.T, start startType) {
	name, before := serviceTest(t, "runs", start)
	runStep(t, name, keep)
	remove(t, name)
	register(t, name, startAuto)
	runStep(t, name, write)
	runStep(t, name, unwrite)
	remove(t, name)
	register(t, name, start)
	runStep(t, name, undo)
	if after := stateOf(t, name); !same(before, after) {
		t.Errorf("before %+v\nafter %+v", before, after)
	}
	noNotes(t, name)
	runStep(t, name, undo)
}

// Windows says of a service that a failed upgrade has just made again what it says of
// one that waits for its delayed start.
func TestAStoppedServiceStaysStoppedForTheNextUpgrade(t *testing.T) {
	name, _ := serviceTest(t, "runs", startAuto)
	onHost(t, name, windowsHost.stop)
	runStep(t, name, keep)
	remove(t, name)
	register(t, name, startAuto)
	runStep(t, name, undo)
	onHost(t, name, func(h windowsHost) error {
		status, err := h.svc.Query()
		if status.State != svc.Stopped || status.Win32ExitCode != uint32(windows.ERROR_SERVICE_NEVER_STARTED) {
			t.Errorf("Windows says state %d, exit code %d", status.State, status.Win32ExitCode)
		}
		return err
	})
	if stateOf(t, name).Running {
		t.Error("the next upgrade would start it")
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\MustardSeedNetworks\ServiceStopped`, registry.CREATE_SUB_KEY)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	// Windows makes no lasting key below one that goes with the next restart.
	if _, _, err = registry.CreateKey(key, "lasting", registry.READ); err == nil {
		t.Error("the note outlives a restart", registry.DeleteKey(key, "lasting"))
	}
	runStep(t, name, discard)
	if !stateOf(t, name).Running {
		t.Error("the note stayed")
	}
}

func TestAServiceThatDoesNotStopIsEndedForGood(t *testing.T) {
	was := stopTimeout
	stopTimeout = 2 * time.Second
	t.Cleanup(func() { stopTimeout = was }) // after the test's service is gone
	name, before := serviceTest(t, "hangs", startAuto)
	runStep(t, name, keep)
	time.Sleep(3 * time.Second)                 // its recovery action comes after one
	onHost(t, name, func(h windowsHost) error { // it ended with an error for Windows, which shouldRun goes by
		status, err := h.svc.Query()
		if err == nil && status.State != svc.Stopped {
			err = fmt.Errorf("after keep it is in state %d", status.State)
		}
		return err
	})
	if now := stateOf(t, name); !same(before, now) || !isDisabled(t, name) {
		t.Errorf("after keep: %+v", now)
	}
	runStep(t, name, undo)
	if after := stateOf(t, name); !same(before, after) {
		t.Errorf("before %+v\nafter %+v", before, after)
	}
}

func isDisabled(t *testing.T, name string) (disabled bool) {
	t.Helper()
	onHost(t, name, func(h windowsHost) error {
		config, err := h.svc.Config()
		disabled = config.StartType == mgr.StartDisabled
		return err
	})
	return disabled
}

// Windows starts a failed service again after its delay. The upgrade waits for that, and
// for a long delay it disables the service until it is made again. After ten seconds the
// restart has come, and too little is left to be sure that it was the last.
func TestAnUpgradeWhileWindowsPlansARestart(t *testing.T) {
	undone := func(t *testing.T, name string) { runStep(t, name, undo) }
	cut := func(t *testing.T, name string) {
		runStep(t, name, keep)
		finishUpgrade(t, name)
	}
	const manual = startType(mgr.StartManual)
	for title, test := range map[string]struct {
		delay    time.Duration
		start    startType
		waits    time.Duration // at least
		disabled bool
		again    func(t *testing.T, name string) // what comes after keep
	}{
		"5 s":             {5 * time.Second, startAuto, 5 * time.Second, false, finishUpgrade},
		"10 s":            {10 * time.Second, startAuto, 10 * time.Second, true, finishUpgrade},
		"10 min":          {10 * time.Minute, startAuto, 0, true, finishUpgrade},
		"10 min, manual":  {10 * time.Minute, manual, 0, true, finishUpgrade},
		"10 min, undone":  {10 * time.Minute, manual, 0, true, undone},
		"10 min, cut off": {10 * time.Minute, manual, 0, true, cut},
		"disabled before": {10 * time.Minute, startDisabled, 0, true, finishUpgrade},
	} {
		t.Run(title, func(t *testing.T) {
			name, _ := serviceTest(t, "runs", startAuto)
			t.Cleanup(func() { // or the end of the test waits for a restart as well
				onHost(t, name, func(h windowsHost) error { return h.svc.ResetRecoveryActions() })
			})
			onHost(t, name, func(h windowsHost) error {
				return h.svc.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: test.delay}}, 77)
			})
			onHost(t, name, func(h windowsHost) error { return h.setStart(test.start, true) })
			before := stateOf(t, name)
			crash(t, name)
			began := time.Now()
			runStep(t, name, keep)
			if took := time.Since(began); took < test.waits || test.waits == 0 && took > 3*time.Second || took > 16*time.Second {
				t.Errorf("keep took %s", took)
			}
			if got, want := isDisabled(t, name), test.disabled; got != want {
				t.Errorf("disabled: %t, want %t", got, want)
			}
			if now := stateOf(t, name); now.Start != test.start {
				t.Errorf("after keep its start type counts as %d, want %d", now.Start, test.start)
			}
			test.again(t, name)
			if after := stateOf(t, name); !same(before, after) {
				t.Errorf("before %+v\nafter %+v", before, after)
			}
			if held, err := keptsettings.HeldOff(name); held != nil || err != nil {
				t.Errorf("the record of the disabling stayed: %+v, %v", held, err)
			}
		})
	}
}

// Windows can start a service only after the upgrade that failed during it. One that did
// not run before has no recovery until it is stopped again.
func TestAStoppedServiceThatFailsDuringTheUpgradeStaysStopped(t *testing.T) {
	was := stopTimeout
	stopTimeout = time.Second
	t.Cleanup(func() { stopTimeout = was })
	for title, start := range map[string]startType{"automatic": startAuto, "manual": startType(mgr.StartManual)} {
		t.Run(title, func(t *testing.T) {
			name, _ := serviceTest(t, "runs", start)
			const delay = 5 * time.Second
			onHost(t, name, func(h windowsHost) error {
				return h.svc.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: delay}}, 77)
			})
			onHost(t, name, windowsHost.stop)
			before := stateOf(t, name)
			if before.Running {
				t.Fatalf("it counts as one that should run: %+v", before)
			}
			runStep(t, name, keep)
			remove(t, name)
			register(t, name, startAuto)
			runStep(t, name, write)
			restarts(t, name, 0)
			onHost(t, name, windowsHost.start)
			crash(t, name)
			runStep(t, name, settle)
			restarts(t, name, delay)
			after := stateOf(t, name)
			if !after.Settings.equal(before.Settings) || after.Start != before.Start {
				t.Errorf("before %+v\nafter %+v", before, after)
			}
			for end := time.Now().Add(delay + 3*time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
				onHost(t, name, func(h windowsHost) error {
					status, err := h.svc.Query()
					if status.State != svc.Stopped {
						t.Fatalf("Windows has started it again: state %d", status.State)
					}
					return err
				})
			}
			runStep(t, name, forget)
			noNotes(t, name)
			startsAgain(t, name, delay)
		})
	}
}

// restarts checks what the service manager itself does after a failure, which goes by its
// own copy of the settings. A delay of 0 is no restart.
func restarts(t *testing.T, name string, delay time.Duration) {
	t.Helper()
	onHost(t, name, func(h windowsHost) error {
		actions, err := h.svc.RecoveryActions()
		if got := len(actions) > 0 && actions[0] == (mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: delay}); got != (delay > 0) {
			t.Errorf("the service manager's recovery actions = %+v, want a restart after %s", actions, delay)
		}
		return err
	})
}

// startsAgain checks that Windows does start the service again after a failure.
func startsAgain(t *testing.T, name string, delay time.Duration) {
	t.Helper()
	onHost(t, name, windowsHost.start)
	crash(t, name)
	onHost(t, name, func(h windowsHost) error {
		return h.wait(delay+5*time.Second, func(now svc.State) (bool, error) { return now == svc.Running, nil })
	})
}

// The recovery of one that did not run is off until its end. If the computer stops before
// that, the next installer puts it back, whether it succeeds or not.
func TestAnUpgradeThatWasCutOffStillOwesTheRecovery(t *testing.T) {
	for title, finish := range map[string]func(t *testing.T, name string){
		"good": func(t *testing.T, name string) {
			runStep(t, name, keep)
			finishUpgrade(t, name)
		},
		"undone before the service was made again": func(t *testing.T, name string) {
			runStep(t, name, keep)
			runStep(t, name, undo)
			runStep(t, name, forget)
		},
		"undone after it": func(t *testing.T, name string) {
			runStep(t, name, keep)
			remove(t, name)
			register(t, name, startAuto)
			runStep(t, name, write)
			runStep(t, name, unwrite)
			remove(t, name)
			register(t, name, startAuto)
			runStep(t, name, undo)
			runStep(t, name, forget)
		},
		"without another installer": func(t *testing.T, name string) {
			settleLeft := func(left bool) {
				t.Helper()
				if LeftUpgrade(name) != left {
					t.Errorf("the updater finds that something is left: %t, want %t", !left, left)
				}
				if err := SettleLeft(name, t.Output()); err != nil {
					t.Fatal(err)
				}
			}
			settleLeft(false)
			restarts(t, name, 0) // the computer has not started since
			restarted(t, name)
			settleLeft(true)
			settleLeft(false)
			runStep(t, name, forget)
		},
	} {
		t.Run(title, func(t *testing.T) {
			name, _ := serviceTest(t, "runs", startType(mgr.StartManual))
			onHost(t, name, windowsHost.stop)
			before := stateOf(t, name)
			runStep(t, name, keep)
			remove(t, name)
			register(t, name, startAuto)
			runStep(t, name, write)
			onHost(t, name, windowsHost.start)
			if _, set := stateOf(t, name).Settings[recovery]; set {
				t.Fatal("the recovery is on already, so this test shows nothing")
			}
			if title != "without another installer" { // for that one it runs, as after a start of the computer
				onHost(t, name, windowsHost.stop)
			}
			finish(t, name) // the computer stopped before settle
			restarts(t, name, time.Second)
			if after := stateOf(t, name); !same(before, after) {
				t.Errorf("before %+v\nafter %+v", before, after)
			}
			noNotes(t, name)
		})
	}
}

// restarted takes away what a restart of the computer does.
func restarted(t *testing.T, service string) {
	t.Helper()
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\MustardSeedNetworks\ServiceKeptNow`, registry.SET_VALUE|registry.WOW64_64KEY)
	if err == nil {
		err = errors.Join(key.DeleteValue(service), key.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
}

// slowlyStopped is a service whose stop takes until the installer is done, if that goes on
// meanwhile.
type slowlyStopped struct {
	host

	stopping chan<- struct{}
	upgraded <-chan struct{}
}

func (h slowlyStopped) stop() error {
	close(h.stopping)
	select {
	case <-h.upgraded:
	case <-time.After(5 * time.Second):
	}
	return h.host.stop()
}

// The installer has the same package again, for which it makes no new service.
func TestAnInstallerWaitsForTheEndOfACutOne(t *testing.T) {
	name, _ := serviceTest(t, "runs", startType(mgr.StartManual))
	onHost(t, name, windowsHost.stop)
	step := func(do func(host, io.Writer) error) {
		t.Helper()
		if err := onService(do)(Product{Service: name}, t.Output()); err != nil {
			t.Fatal(err)
		}
	}
	step(keep)
	step(write)
	onHost(t, name, windowsHost.start) // the computer stopped before settle, and has started
	restarted(t, name)

	stopping, upgraded, settled := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var done atomic.Bool
	go func() {
		settled <- settleLeft(name, func(h host) error {
			defer done.Store(true)
			return settle(slowlyStopped{h, stopping, upgraded}, t.Output())
		})
	}()
	select {
	case <-stopping:
	case err := <-settled:
		t.Fatalf("the end of the cut one did not come to its stop: %v", err)
	}
	step(keep)
	if !done.Load() {
		t.Error("the installer did not wait")
	}
	step(write)
	onHost(t, name, windowsHost.start)
	close(upgraded)
	if err := <-settled; err != nil {
		t.Errorf("the end of the cut one: %v", err)
	}
	restarts(t, name, 0)
	onHost(t, name, func(h windowsHost) error {
		config, configErr := h.svc.Config()
		status, statusErr := h.svc.Query()
		if config.StartType != mgr.StartAutomatic || status.State != svc.Running {
			t.Errorf("after the installer's start the service has start type %d and state %d", config.StartType, status.State)
		}
		return errors.Join(configErr, statusErr)
	})
	step(settle)
	step(forget)
	restarts(t, name, time.Second)
	noNotes(t, name)
}

// crash ends the service's process, and Windows plans a restart after that.
func crash(t *testing.T, name string) {
	t.Helper()
	onHost(t, name, func(h windowsHost) error {
		status, err := h.svc.Query()
		if err != nil {
			return err
		}
		process, err := os.FindProcess(int(status.ProcessId))
		if err != nil {
			return err
		}
		return errors.Join(process.Kill(), process.Release(), h.waitStopped())
	})
}

// finishUpgrade is the rest of a good one.
func finishUpgrade(t *testing.T, name string) {
	t.Helper()
	remove(t, name)
	register(t, name, startAuto)
	runStep(t, name, write)
	onHost(t, name, windowsHost.start)
	runStep(t, name, settle)
	runStep(t, name, forget)
	noNotes(t, name)
}

// Somebody who sets the start type after a cut decides it, also when they disable the
// service later.
func TestTheRecordOfADisablingGoesWithTheNextChange(t *testing.T) {
	name, _ := serviceTest(t, "runs", startAuto)
	onHost(t, name, func(h windowsHost) error {
		_, err := servicestop.Disable(h.svc, true)
		return err
	})
	if now := stateOf(t, name); now.Start != startAuto {
		t.Errorf("disabled by an upgrade: %+v", now)
	}
	for _, start := range []uint32{mgr.StartManual, mgr.StartDisabled} {
		onHost(t, name, func(h windowsHost) error {
			return windows.ChangeServiceConfig(h.svc.Handle, windows.SERVICE_NO_CHANGE, start, windows.SERVICE_NO_CHANGE,
				nil, nil, nil, nil, nil, nil, nil)
		})
		if now := stateOf(t, name); start != mgr.StartDisabled && now.Start != startType(start) {
			t.Errorf("set to %d by somebody, before the next run: %+v", start, now)
		}
		onHost(t, name, windowsHost.tidyHeldOff)
		if now := stateOf(t, name); now.Start != startType(start) {
			t.Errorf("set to %d by somebody: %+v", start, now)
		}
	}
}

// Windows has started this one, but it refuses after that.
func TestTheOlderServiceRefusesToStart(t *testing.T) {
	for name, start := range map[string]startType{"automatic": startAuto, "disabled": startDisabled} {
		t.Run(name, func(t *testing.T) {
			name, before := serviceTest(t, "starts once:"+filepath.Join(trustedDir(t), "started"), start)
			runStep(t, name, keep)
			remove(t, name)
			register(t, name, start)
			err := withHost(name, func(h host) error { return undo(h, t.Output()) })
			if err == nil || !strings.Contains(err.Error(), "by hand") {
				t.Errorf("undo = %v", err)
			}
			if now := stateOf(t, name); !now.Settings.equal(before.Settings) || now.Start != start {
				t.Errorf("before %+v\nafter %+v", before, now)
			}
			if noted, err := keptsettings.Noted(name); noted != nil || err != nil {
				t.Errorf("the notes stayed (%v)", err)
			}
		})
	}
}

// One that is starting takes no request to stop, and may not be ended for that.
func TestAServiceThatIsStartingFinishesThatFirst(t *testing.T) {
	name, _ := serviceTest(t, "starts slowly", startAuto)
	onHost(t, name, windowsHost.stop)
	onHost(t, name, func(h windowsHost) error {
		err := h.svc.Start() // and not h.start, which waits until it runs
		if err != nil {
			return err
		}
		status, err := h.svc.Query()
		if err == nil && status.State != svc.StartPending {
			err = fmt.Errorf("it is in state %d, so this test shows nothing", status.State)
		}
		return errors.Join(err, h.stop())
	})
	onHost(t, name, func(h windowsHost) error {
		status, err := h.svc.Query()
		if err == nil && (status.State != svc.Stopped || status.Win32ExitCode != 0) {
			err = fmt.Errorf("it is in state %d with exit code %d", status.State, status.Win32ExitCode)
		}
		return err
	})
	if now := stateOf(t, name); now.Start != startAuto || now.Running {
		t.Errorf("after stop: %+v", now)
	}
}

// A service that somebody stopped stays stopped, unless the product's own update,
// which is a process that waits for the installer, did it.
func TestAStoppedServiceShouldRunOnlyDuringAnUpdate(t *testing.T) {
	name, _ := serviceTest(t, "runs", startAuto)
	onHost(t, name, windowsHost.stop)
	if stateOf(t, name).Running {
		t.Error("a stopped service should run")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		argument string
		want     bool
	}{{"serve", false}, {"update", true}} {
		other := exec.CommandContext(t.Context(), exe, "-test.run=^TestServiceHelper$", test.argument)
		other.Env = append(os.Environ(), modeEnv+"=waits")
		if err = other.Start(); err != nil {
			t.Fatal(err)
		}
		if got := stateOf(t, name).Running; got != test.want {
			t.Errorf("while %q runs: should run = %t", test.argument, got)
		}
		_ = other.Process.Kill()
		_ = other.Wait()
		if stateOf(t, name).Running {
			t.Errorf("after %q ended the service should run", test.argument)
		}
	}
}

func TestDamagedNotesSayWhereTheyAre(t *testing.T) {
	name, before := serviceTest(t, "runs", startAuto)
	for _, data := range []string{`{"stage":"noted","settings":{"Environment":SECRET`, `{"stage":"SECRET"}`} {
		if err := keptsettings.Note(name, []byte(data)); err != nil {
			t.Fatal(err)
		}
		err := withHost(name, func(h host) error { return keep(h, t.Output()) })
		if err == nil || !strings.Contains(err.Error(), "ServiceKept") || !strings.Contains(err.Error(), name) ||
			strings.Contains(err.Error(), "SECRET") {
			t.Errorf("keep = %v", err)
		}
	}
	if now := stateOf(t, name); !same(before, now) {
		t.Errorf("before %+v\nafter %+v", before, now)
	}
}

func TestParseRecovery(t *testing.T) {
	good := slices.Concat([]byte{77, 0, 0, 0}, make([]byte, 8), []byte{1, 0, 0, 0}, []byte{20, 0, 0, 0}, []byte{1, 0, 0, 0, 0xe8, 3, 0, 0})
	reset, actions, err := parseRecovery(good)
	if err != nil || reset != 77 || !slices.Equal(actions, []mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: time.Second}}) {
		t.Errorf("parseRecovery = %d, %+v, %v", reset, actions, err)
	}
	for _, bad := range [][]byte{good[:19], good[:27], slices.Concat(good[:12], []byte{0xff, 0xff, 0xff, 0xff}, good[16:])} {
		if _, _, err = parseRecovery(bad); err == nil {
			t.Errorf("parseRecovery(%x) succeeded", bad)
		}
	}
}
