// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
