// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// besidePackages is a fixture whose updater comes across lock, with the mode automatic.
func besidePackages(t *testing.T, lock *packageLock) (*fixture, update.CLI) {
	t.Helper()
	f := beforeUpdate(t)
	update.SetPackageLocks(f.updater, lock.locks)
	if err := update.SaveSettings(f.dataDir, update.Settings{Mode: update.ModeAutomatic}); err != nil {
		t.Fatal(err)
	}
	c := update.CLI{
		Product: f.updater.Product, Running: "0.28.0", DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
		LockDir: f.updater.LockDir, SetupComplete: func() (bool, error) { return true, nil }, Log: slog.New(slog.DiscardHandler), Out: io.Discard,
	}
	update.SetUpdater(&c, f.updater)
	return f, c
}

// wantNotBegun fails unless nothing was changed and the status names who holds the lock.
func wantNotBegun(t *testing.T, f *fixture, lock *packageLock) {
	t.Helper()
	if len(f.method.calls) != 0 || f.unfinished() || f.read(t, "installed") != "v0.28.0" {
		t.Errorf("it changed something: %v, unfinished: %v", f.method.calls, f.unfinished())
	}
	st, _, err := update.LoadStatus(f.dataDir)
	if err != nil || st.Outcome != update.OutcomePackagesBusy || !strings.Contains(st.Error, fmt.Sprintf("process %d", lock.pid)) ||
		!strings.Contains(st.Error, "nothing was changed") {
		t.Errorf("status = %+v, %v", st, err)
	}
}

// runRaised is the repeated run once packages can be changed, and the run that starts because
// the request, which was asked, is written again.
func runRaised(t *testing.T, f *fixture, c update.CLI, asked os.FileInfo) {
	t.Helper()
	if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil {
		t.Errorf("Run = %v", err)
	}
	if len(f.method.calls) != 0 {
		t.Errorf("the repeated run touched the service: %v", f.method.calls)
	}
	now, err := os.Stat(filepath.Join(f.dataDir, update.RequestName))
	if err != nil || os.SameFile(asked, now) {
		t.Fatalf("the request was not written again: %v", err)
	}
	if err = c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Errorf("Run = %v", err)
	}
}

func TestARequestedUpdateWaitsForThePackageManager(t *testing.T) {
	lock := holdPackages(t)
	f, c := besidePackages(t, lock)
	askForInstall(t, f, update.TriggerRequest)
	request := filepath.Join(f.dataDir, update.RequestName)
	asked, err := os.Stat(request)
	if err != nil {
		t.Fatal(err)
	}
	lock.held = true
	for _, args := range []update.Args{{Scheduled: true}, {Settle: true}, {Settle: true}, {Scheduled: true}, {Settle: true}} {
		if err = c.RunPrivileged(t.Context(), args); err != nil {
			t.Errorf("%+v: Run = %v", args, err)
		}
		wantNotBegun(t, f, lock)
		// A request that is written again starts the updater again, without end.
		if now, statErr := os.Stat(request); statErr != nil || !os.SameFile(asked, now) || !now.ModTime().Equal(asked.ModTime()) {
			t.Fatalf("%+v: the request was written again or is gone: %v", args, statErr)
		}
	}
	lock.held = false
	runRaised(t, f, c, asked)
	if got := f.read(t, "installed"); got != "v0.29.0" {
		t.Errorf("once packages could be changed, %s is installed: %v", got, f.method.calls)
	}
	if _, found, pendingErr := update.PendingRequest(f.dataDir); pendingErr != nil || found {
		t.Errorf("the request still waits: %v, %v", found, pendingErr)
	}
	calls := len(f.method.calls)
	if err = c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil || len(f.method.calls) != calls {
		t.Errorf("the next run = %v, and did %v", err, f.method.calls[calls:])
	}
}

// The lock is taken at each step in turn. As long as the service was not stopped, the update
// waits, and what was asked for is not lost.
func TestALockThatIsTakenDuringTheDownload(t *testing.T) {
	lock := holdPackages(t)
	waited := 0
	for at := 1; ; at++ {
		lock.held = false
		f, c := besidePackages(t, lock)
		askForInstall(t, f, update.TriggerRequest)
		count := 0
		update.SetAfterStep(f.updater, func() {
			if count++; count == at {
				lock.held = !slices.Contains(f.method.calls, "stop")
			}
		})
		if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
			t.Fatalf("step %d: Run = %v", at, err)
		}
		update.SetAfterStep(f.updater, nil)
		if count < at || slices.Contains(f.method.calls, "stop") {
			break
		}
		waited++
		wantNotBegun(t, f, lock)
		if req, found, err := update.PendingRequest(f.dataDir); err != nil || !found || req.By != "admin" || req.Trigger != update.TriggerRequest {
			t.Errorf("step %d: the request is %+v, %v, %v", at, req, found, err)
		}
		asked, err := os.Stat(filepath.Join(f.dataDir, update.RequestName))
		if err != nil {
			t.Fatal(err)
		}
		lock.held = false
		runRaised(t, f, c, asked)
		if got := f.read(t, "installed"); got != "v0.29.0" {
			t.Errorf("step %d: once packages could be changed, %s is installed: %v", at, got, f.method.calls)
		}
	}
	if waited == 0 {
		t.Error("the lock was never taken before the service was stopped, so this shows nothing")
	}
}

func TestAnAutomaticUpdateComesAgainTheNextNight(t *testing.T) {
	lock := holdPackages(t)
	f, c := besidePackages(t, lock)
	lock.held = true
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Errorf("Run = %v", err)
	}
	wantNotBegun(t, f, lock)
	lock.held = false
	if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil || len(f.method.calls) != 0 {
		t.Errorf("before the night, Run = %v, and it did %v", err, f.method.calls)
	}
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil || f.read(t, "installed") != "v0.29.0" {
		t.Errorf("the next night, Run = %v: %v", err, f.method.calls)
	}
}

// The person at the terminal reads why. What was asked for on the page goes on waiting.
func TestAnUpdateByHandSaysThatPackagesChange(t *testing.T) {
	for _, late := range []bool{false, true} {
		for _, asked := range []bool{false, true} {
			t.Run(fmt.Sprintf("late %v, asked %v", late, asked), func(t *testing.T) {
				lock := holdPackages(t)
				f, c := besidePackages(t, lock)
				if asked {
					askForInstall(t, f, update.TriggerRequest)
				}
				lock.held = !late
				update.SetAfterStep(f.updater, func() { lock.held = true })
				if err := c.RunPrivileged(t.Context(), update.Args{}); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
					t.Errorf("Run = %v, want why it did not begin", err)
				}
				if len(f.method.calls) != 0 || f.read(t, "installed") != "v0.28.0" {
					t.Errorf("it changed something: %v", f.method.calls)
				}
				if st, found, err := update.LoadStatus(f.dataDir); err != nil || found {
					t.Errorf("the status says that it is tried again: %+v, %v", st, err)
				}
				if req, found, err := update.PendingRequest(f.dataDir); err != nil || found != asked || asked && req.By != "admin" {
					t.Errorf("the waiting request is %+v, %v, %v", req, found, err)
				}
			})
		}
	}
}

// Only Linux locks its packages, and the uninstallers for macOS run --settle.
func TestWithoutAPackageLockNoRequestIsRaised(t *testing.T) {
	lock := holdPackages(t)
	f, c := besidePackages(t, lock)
	askForInstall(t, f, update.TriggerRequest)
	lock.held = true
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Fatal(err)
	}
	wantNotBegun(t, f, lock)
	request := filepath.Join(f.dataDir, update.RequestName)
	before, err := os.Stat(request)
	if err != nil {
		t.Fatal(err)
	}
	update.SetPackageLocks(f.updater, nil)
	if err = c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil {
		t.Errorf("Run = %v", err)
	}
	if after, statErr := os.Stat(request); statErr != nil || !os.SameFile(before, after) {
		t.Errorf("the request was written again: %v", statErr)
	}
}

// A run by hand holds the run lock while the request starts the updater, which then writes
// that a run is active. No service raises the request after such a run.
func TestARequestThatAlsoWaitedForARunIsRaised(t *testing.T) {
	lock := holdPackages(t)
	f, c := besidePackages(t, lock)
	askForInstall(t, f, update.TriggerRequest)
	lock.held = true
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Fatal(err)
	}
	wantNotBegun(t, f, lock)
	unlock, err := update.NewRunGuard(f.dataDir).Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := update.LoadStatus(f.dataDir); st.Outcome != update.OutcomeRunActive {
		t.Fatalf("status = %+v, want a run that is active", st)
	}
	request := filepath.Join(f.dataDir, update.RequestName)
	asked, err := os.Stat(request)
	if err != nil {
		t.Fatal(err)
	}
	lock.held = false
	if err = c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil {
		t.Fatal(err)
	}
	if now, statErr := os.Stat(request); statErr != nil || !os.SameFile(asked, now) {
		t.Fatalf("the request was written again while a run is active: %v", statErr)
	}
	unlock()
	runRaised(t, f, c, asked)
	if got := f.read(t, "installed"); got != "v0.29.0" {
		t.Errorf("after the run, %s is installed: %v", got, f.method.calls)
	}
}

// What somebody asks for while the update is downloaded is theirs, also if the update then
// has to wait.
func TestARequestMadeDuringTheDownloadStays(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(fmt.Sprintf("packages change %v", busy), func(t *testing.T) {
			lock := holdPackages(t)
			f, c := besidePackages(t, lock)
			askForInstall(t, f, update.TriggerRequest)
			rollback := update.Request{
				Action: update.ActionRollback, Trigger: update.TriggerRequest,
				RequestedAt: time.Now().UTC(), By: "admin", Version: "0.27.0",
			}
			made := false
			update.SetAfterStep(f.updater, func() {
				if made || slices.Contains(f.method.calls, "stop") {
					return
				}
				made, lock.held = true, busy
				if err := update.SaveRequest(f.dataDir, rollback); err != nil {
					t.Error(err)
				}
			})
			if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
				t.Errorf("Run = %v", err)
			}
			if req, found, err := update.PendingRequest(f.dataDir); !made || err != nil || !found || req != rollback {
				t.Errorf("the waiting request is %+v, %v, %v; made: %v", req, found, err, made)
			}
		})
	}
}

// The service raises the request whenever one of its runs ends, which can be at any time. It
// is still the request that this update answers, and must not bring the release once more.
func TestARequestThatIsRaisedDuringItsUpdateIsAnswered(t *testing.T) {
	for _, late := range []bool{false, true} {
		for _, works := range []bool{false, true} {
			t.Run(fmt.Sprintf("after the stop %v, the release works %v", late, works), func(t *testing.T) {
				f, c := besidePackages(t, holdPackages(t))
				f.healthy = func(version string) bool { return works || version != "0.29.0" }
				askForInstall(t, f, update.TriggerRequest)
				asked, _, err := update.PendingRequest(f.dataDir)
				if err != nil {
					t.Fatal(err)
				}
				asked.AskedAt, asked.RequestedAt = asked.RequestedAt, asked.RequestedAt.Add(time.Minute)
				raised := false
				f.updater.Method = steppedMethod{f.method, func() {}}
				update.SetAfterStep(f.updater, func() {
					if raised || slices.Contains(f.method.calls, "stop") != late {
						return
					}
					raised = true
					if saveErr := update.SaveRequest(f.dataDir, asked); saveErr != nil {
						t.Error(saveErr)
					}
				})
				err = c.RunPrivileged(t.Context(), update.Args{Scheduled: true})
				if _, found, reqErr := update.PendingRequest(f.dataDir); !raised || (err == nil) != works || reqErr != nil || found {
					t.Errorf("Run = %v; raised: %v, and the request still waits: %v, %v", err, raised, found, reqErr)
				}
			})
		}
	}
}

// Cut off right after the undoing of a release that failed, the request must not install
// that release again.
func TestARequestIsTakenBeforeTheServiceIsStopped(t *testing.T) {
	f, c := besidePackages(t, holdPackages(t))
	askForInstall(t, f, update.TriggerRequest)
	stopped := false
	f.updater.Method = steppedMethod{f.method, func() {
		if stopped || !slices.Contains(f.method.calls, "stop") {
			return
		}
		stopped = true
		if _, found, err := update.PendingRequest(f.dataDir); err != nil || found {
			t.Errorf("the request still waits: %v, %v", found, err)
		}
	}}
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil || !stopped {
		t.Errorf("Run = %v; stopped: %v", err, stopped)
	}
}

// A data directory can outlast its product, and a later installation must not carry out
// what somebody asked for days ago.
func TestARequestDoesNotWaitForPackagesForEver(t *testing.T) {
	for _, args := range []update.Args{{Settle: true}, {Scheduled: true}} {
		for _, raised := range []bool{false, true} {
			for _, held := range []bool{false, true} {
				t.Run(fmt.Sprintf("settle %v, raised %v, held %v", args.Settle, raised, held), func(t *testing.T) {
					lock := holdPackages(t)
					f, c := besidePackages(t, lock)
					run := func(args update.Args) {
						if err := c.RunPrivileged(t.Context(), args); err != nil {
							t.Fatal(err)
						}
					}
					askForInstall(t, f, update.TriggerRequest)
					lock.held = true
					run(update.Args{Scheduled: true})
					if raised {
						lock.held = false
						run(update.Args{Settle: true})
						lock.held = true
						run(update.Args{Scheduled: true})
					}
					older(t, f, 23*time.Hour)
					run(args)
					if _, found, err := update.PendingRequest(f.dataDir); err != nil || !found {
						t.Fatalf("it was dropped before a day had passed: %v", err)
					}
					older(t, f, time.Hour)
					lock.held = held
					// Tonight's own run would answer it too.
					if err := update.SaveSettings(f.dataDir, update.Settings{Mode: update.ModeCheck}); err != nil {
						t.Fatal(err)
					}
					run(args)
					if _, found, err := update.PendingRequest(f.dataDir); err != nil || found {
						t.Errorf("it still waits: %v, %v", found, err)
					}
					st, _, err := update.LoadStatus(f.dataDir)
					if err != nil || st.Outcome != update.OutcomeFailed || st.Cause != update.CausePackagesBusy || !strings.Contains(st.Error, "ask again") {
						t.Errorf("status = %+v, %v", st, err)
					}
					if len(f.method.calls) != 0 || f.read(t, "installed") != "v0.28.0" {
						t.Errorf("it changed something: %v", f.method.calls)
					}
				})
			}
		}
	}
}

// An update that has begun just before the day is over still answers its request.
func TestARequestIsNotTooLateDuringItsUpdate(t *testing.T) {
	lock := holdPackages(t)
	f, c := besidePackages(t, lock)
	askForInstall(t, f, update.TriggerRequest)
	lock.held = true
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Fatal(err)
	}
	older(t, f, 25*time.Hour)
	ended, err := update.HoldRunning(f.updater)
	if err != nil {
		t.Fatal(err)
	}
	defer ended()
	if err = c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil {
		t.Fatal(err)
	}
	if _, found, reqErr := update.PendingRequest(f.dataDir); reqErr != nil || !found {
		t.Errorf("the request was dropped: %v", reqErr)
	}
	if st, _, _ := update.LoadStatus(f.dataDir); st.Outcome != update.OutcomePackagesBusy {
		t.Errorf("status = %+v", st)
	}
}

// A computer without a clock of its own starts with an old time, which is set later. The run
// at its start must not take a request for one from the future.
func TestARequestFromTheFutureDoesNotWaitForEver(t *testing.T) {
	lock := holdPackages(t)
	f, c := besidePackages(t, lock)
	askForInstall(t, f, update.TriggerRequest)
	lock.held = true
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Fatal(err)
	}
	older(t, f, -time.Hour)
	for _, run := range []update.Args{{Settle: true}, {Scheduled: true}} {
		if err := c.RunPrivileged(t.Context(), run); err != nil {
			t.Fatal(err)
		}
		if _, found, err := update.PendingRequest(f.dataDir); err != nil || found != run.Settle {
			t.Errorf("after %+v it waits: %v, %v", run, found, err)
		}
	}
}

// What stands in the place of the updater's lock stops no run, as without a request.
func TestAnOverdueRequestStopsNoRunWithoutTheLock(t *testing.T) {
	lock := holdPackages(t)
	f, c := besidePackages(t, lock)
	askForInstall(t, f, update.TriggerRequest)
	lock.held = true
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Fatal(err)
	}
	older(t, f, 25*time.Hour)
	inPlace := filepath.Join(filepath.Dir(f.dataDir), ".widget-updating", "lock")
	if err := errors.Join(os.Remove(inPlace), os.Mkdir(inPlace, 0o700)); err != nil {
		t.Fatal(err)
	}
	if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil {
		t.Errorf("the run at the start of the computer = %v", err)
	}
	lock.held = false
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil || f.read(t, "installed") != "v0.29.0" {
		t.Errorf("the scheduled run = %v, installed: %s", err, f.read(t, "installed"))
	}
}

// older makes the waiting request one that was asked for that much earlier.
func older(t *testing.T, f *fixture, by time.Duration) {
	t.Helper()
	req, found, err := update.PendingRequest(f.dataDir)
	if err != nil || !found {
		t.Fatalf("no request waits: %v", err)
	}
	if req.AskedAt.IsZero() {
		req.RequestedAt = req.RequestedAt.Add(-by)
	} else {
		req.AskedAt = req.AskedAt.Add(-by)
	}
	if err = update.SaveRequest(f.dataDir, req); err != nil {
		t.Fatal(err)
	}
}

// Another program begins to change packages while the service is stopped for the update. The
// package command isn't run: it would fail, or wait for minutes on Windows. A cut in the
// meantime finds the attempt with its mark.
func TestAProgramThatChangesPackagesMeanwhileIsNotWaitedFor(t *testing.T) {
	lock := holdPackages(t)
	for at := 1; ; at++ {
		lock.held = false
		f, _ := besidePackages(t, lock)
		askForInstall(t, f, update.TriggerRequest)
		steps := 0
		cut := cutAt(t, f.updater, func() {
			if lock.held = lock.held || f.unfinished(); lock.held {
				if steps++; steps == at {
					panic(powerCut{})
				}
			}
		})
		if slices.Contains(f.method.calls, "apply v0.29.0") {
			t.Fatalf("step %d: it did %v", at, f.method.calls)
		}
		if !cut {
			st, _, err := update.LoadStatus(f.dataDir)
			if err != nil || st.Outcome != update.OutcomePackagesBusy || f.unfinished() || f.method.calls[len(f.method.calls)-1] != "start" {
				t.Errorf("status %+v, %v, unfinished: %v, and it did %v", st, err, f.unfinished(), f.method.calls)
			}
			if _, found, err := update.PendingRequest(f.dataDir); err != nil || !found {
				t.Errorf("the request is gone: %v", err)
			}
			if at < 3 {
				t.Errorf("only %d steps were cut", at-1)
			}
			return
		}
		if !f.unfinished() {
			continue
		}
		lock.held = false
		f.method.calls = nil
		f.healthy = func(string) bool { return slices.Contains(f.method.calls, "reapply v0.28.0") }
		writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved since")
		settle(t, f)
		if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v0.28.0 saved since" {
			t.Errorf("step %d: there is %q", at, got)
		}
	}
}
