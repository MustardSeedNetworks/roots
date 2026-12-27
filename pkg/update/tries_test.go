// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func triesNote(f *fixture) string {
	return filepath.Join(filepath.Dir(f.dataDir), ".widget-updating", "tries.json")
}

func stillAsked(t *testing.T, f *fixture) (update.Request, bool) {
	t.Helper()
	req, found, err := update.PendingRequest(f.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	return req, found
}

// Wherever a run is ended before the package is there, the request waits, or the attempt is
// on record and its outcome says what became of it.
func TestARequestIsNotLostWithTheRunThatAnswersIt(t *testing.T) {
	waited, recorded := 0, 0
	for at := 1; ; at++ {
		f := beforeUpdate(t)
		askForInstall(t, f, update.TriggerRequest)
		count := 0
		step := func() {
			if count++; count == at {
				panic(powerCut{})
			}
		}
		f.updater.Method = steppedMethod{f.method, step}
		if !cutAt(t, f.updater, step) {
			break
		}
		applied := slices.Contains(f.method.calls, "apply v0.29.0")
		unfinished := f.unfinished()
		_, waits := stillAsked(t, f)
		switch {
		case applied:
		case unfinished:
			recorded++
			if st, _, err := update.LoadStatus(f.dataDir); !waits && (err != nil || st.Outcome != update.OutcomeUnsettled) {
				t.Errorf("step %d: the request is gone, and the status is %+v, %v", at, st, err)
			}
		case !waits:
			t.Errorf("step %d: the request is gone, and nothing is on record; calls %v", at, f.method.calls)
		default:
			waited++
			f.updater.Method = f.method
			if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
				t.Errorf("step %d: the next run = %q, %v; want 0.29.0", at, got, err)
			}
			if _, still := stillAsked(t, f); still {
				t.Errorf("step %d: the request that was answered still waits", at)
			}
		}
		if applied {
			break
		}
	}
	if waited < 3 || recorded == 0 {
		t.Errorf("the request waited after %d cuts, and the attempt was on record after %d: the test is not cutting where it thinks", waited, recorded)
	}
}

// Somebody asks again while the update is under way.
func TestANewerRequestIsNeverReplaced(t *testing.T) {
	for name, cut := range map[string]bool{"the run goes on": false, "the run is ended": true} {
		t.Run(name, func(t *testing.T) {
			saved := 0
			for at := 1; ; at++ {
				f := beforeUpdate(t)
				askForInstall(t, f, update.TriggerRequest)
				newer := update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now().Add(time.Second).UTC(), By: "somebody else"}
				count, asked := 0, false
				step := func() {
					if _, err := os.Lstat(triesNote(f)); err != nil && !asked && count == 0 {
						return // the run has not begun with the request
					}
					if count++; count != at {
						return
					}
					asked = true
					if err := update.SaveRequest(f.dataDir, newer); err != nil {
						t.Fatal(err)
					}
					if cut {
						panic(powerCut{})
					}
				}
				f.updater.Method = steppedMethod{f.method, step}
				cutAt(t, f.updater, step)
				if !asked {
					break
				}
				saved++
				if got, found := stillAsked(t, f); !found || got.By != newer.By {
					t.Errorf("step %d: %+v waits, %t; want the newer request", at, got, found)
				}
			}
			if saved < 5 {
				t.Errorf("asked at %d steps only: the test does not look where it thinks", saved)
			}
		})
	}
}

// Whatever ends the run may do so each time, at any step before the attempt is on record.
func TestARequestWhoseRunsAreCutShortIsDroppedInTheEnd(t *testing.T) {
	steps := 0
	for at := 1; ; at++ {
		f := beforeUpdate(t)
		askForInstall(t, f, update.TriggerRequest)
		if !cutTwice(t, f, at) {
			break
		}
		steps++
		stops, lookups := f.method.stops, 0
		f.updater.Source = fakeSource{latest: "v0.29.0", lookups: &lookups}
		err := update.RunScheduled(t.Context(), f.updater)
		if err == nil || !strings.Contains(err.Error(), "ask again") || f.method.stops != stops || lookups != 0 {
			t.Errorf("step %d: the third run = %v, stopped the service: %t, looked for a release %d times", at, err, f.method.stops != stops, lookups)
		}
		if calls := f.method.calls; len(calls) > 0 && calls[len(calls)-1] != "start" {
			t.Errorf("step %d: calls %v, want the service started in the end", at, calls)
		}
		st, _, err := update.LoadStatus(f.dataDir)
		if err != nil || st.Outcome != update.OutcomeFailed || st.Cause != update.CauseCutShort || !strings.Contains(st.Error, "ask again") {
			t.Errorf("step %d: status = %+v, %v", at, st, err)
		}
		if _, found := stillAsked(t, f); found {
			t.Errorf("step %d: the request still waits", at)
		}
		if _, err = os.Lstat(triesNote(f)); !os.IsNotExist(err) {
			t.Errorf("step %d: the count stays: %v", at, err)
		}
		// Asked again, it is begun again.
		askForInstall(t, f, update.TriggerRequest)
		if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
			t.Errorf("step %d: asked again, Run = %q, %v; want 0.29.0", at, got, err)
		}
	}
	if steps < 2 {
		t.Errorf("cut at %d steps only: the test is not cutting where it thinks", steps)
	}
}

// cutTwice ends two runs in a row at a step after the request was counted. It is false if the
// attempt is on record by then.
func cutTwice(t *testing.T, f *fixture, at int) bool {
	t.Helper()
	for try := 1; try <= 2; try++ {
		count, noted := 0, readTries(t, f)
		step := func() {
			if count == 0 && readTries(t, f) == noted {
				return
			}
			if count++; count == at {
				panic(powerCut{})
			}
		}
		f.updater.Method = steppedMethod{f.method, step}
		cut := cutAt(t, f.updater, step)
		f.updater.Method = f.method
		if !cut || f.unfinished() {
			return false
		}
		// The service raises it meanwhile, which changes its time.
		if _, raised, err := update.RaiseRequest(f.dataDir, "0.28.0"); err != nil || !raised {
			t.Fatalf("step %d: after try %d the request does not wait: %v", at, try, err)
		}
	}
	return true
}

func readTries(t *testing.T, f *fixture) string {
	t.Helper()
	noted, err := os.ReadFile(triesNote(f))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(noted)
}

// Somebody is there, so that is not refused.
func TestAnInstallByHandIsNotCounted(t *testing.T) {
	f := beforeUpdate(t)
	askForInstall(t, f, update.TriggerRequest)
	if !cutTwice(t, f, 1) {
		t.Fatal("the runs were not cut short")
	}
	update.SetRequest(f.updater, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "cli"})
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Errorf("Run = %q, %v; want 0.29.0", got, err)
	}
	if _, found := stillAsked(t, f); found {
		t.Error("the install by hand did not answer the waiting request")
	}
}

// Nothing was cut short there, however often it happens.
func TestAnUpdateThatIsTurnedAwayIsNotCounted(t *testing.T) {
	f := beforeUpdate(t)
	t.Cleanup(update.Installing(func() bool { return false }))
	askForInstall(t, f, update.TriggerRequest)
	f.updater.Method = neverItsTurn{f.method}
	for try := range 3 {
		if err := update.RunScheduled(t.Context(), f.updater); err != nil {
			t.Fatalf("try %d: Run = %v", try+1, err)
		}
		if _, found := stillAsked(t, f); !found || readTries(t, f) != "" {
			t.Fatalf("try %d: the request waits: %t, counted: %q", try+1, found, readTries(t, f))
		}
	}
	f.updater.Method = f.method
	if err := update.RunScheduled(t.Context(), f.updater); err != nil || f.read(t, "installed") != "v0.29.0" {
		t.Errorf("after that, Run = %v, and %s is installed", err, f.read(t, "installed"))
	}
}

// It comes again the next night, so it does not start the updater at once after a cut.
func TestAnAutomaticRequestGoesBeforeTheServiceIsStopped(t *testing.T) {
	f := beforeUpdate(t)
	askForInstall(t, f, update.TriggerAutomatic)
	if err := update.SaveSettings(f.dataDir, update.Settings{Mode: update.ModeAutomatic}); err != nil {
		t.Fatal(err)
	}
	step := func() {
		if slices.Contains(f.method.calls, "stop") {
			panic(powerCut{})
		}
	}
	f.updater.Method = steppedMethod{f.method, step}
	if !cutAt(t, f.updater, step) || f.unfinished() {
		t.Fatal("the run was not ended right after the stop")
	}
	if _, found := stillAsked(t, f); found || readTries(t, f) != "" {
		t.Errorf("the request waits: %t, counted: %q", found, readTries(t, f))
	}
}

// The copy of the data was made while the request waited. Going back to it, whole or cut off
// anywhere, must not bring the release once more.
func TestARequestDoesNotComeBackWithTheData(t *testing.T) {
	cuts := 0
	for at := 1; ; at++ {
		f := failingUpdate(t)
		askForInstall(t, f, update.TriggerRequest)
		count := 0
		step := func() {
			if !slices.Contains(f.method.calls, "apply v0.29.0") {
				return
			}
			if count++; count == at {
				panic(powerCut{})
			}
		}
		f.updater.Method = steppedMethod{f.method, step}
		cut := cutAt(t, f.updater, step)
		f.updater.Method = f.method
		if cut {
			cuts++
			f.updater.Running = afterCut(f, "0.28.0")
			_, err := f.updater.Run(t.Context())
			t.Logf("step %d: the next run = %v", at, err)
		}
		if _, found := stillAsked(t, f); found || f.read(t, "installed") != "v0.28.0" {
			t.Errorf("step %d: %s is installed, and the request waits: %t", at, f.read(t, "installed"), found)
		}
		if !cut {
			break
		}
	}
	if cuts < 5 {
		t.Errorf("%d cuts only: the test is not cutting where it thinks", cuts)
	}
}

// heldAtTheLastLook is an update that is asked for and finds an installer at work right
// before its package command, when the request is gone and the attempt is on record. held
// reports whether it has come to that.
func heldAtTheLastLook(t *testing.T) (f *fixture, held func() bool, release func()) {
	t.Helper()
	f = beforeUpdate(t)
	askForInstall(t, f, update.TriggerRequest)
	found, free := false, false
	t.Cleanup(update.Installing(func() bool {
		if _, waits := stillAsked(t, f); !waits && f.unfinished() {
			found = true
		}
		return found && !free
	}))
	return f, func() bool { return found }, func() { free = true }
}

func TestARequestIsPutBackOnceIfTheLastLookFindsAnInstaller(t *testing.T) {
	f, held, release := heldAtTheLastLook(t)
	asked, _ := stillAsked(t, f)
	var last os.FileInfo
	written := 0
	update.SetAfterStep(f.updater, func() {
		if !held() {
			return
		}
		now, err := os.Lstat(filepath.Join(f.dataDir, update.RequestName))
		if err == nil && (last == nil || !os.SameFile(last, now) || !now.ModTime().Equal(last.ModTime())) {
			written++
			last = now
		}
	})
	if err := update.RunScheduled(t.Context(), f.updater); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if !held() || slices.Contains(f.method.calls, "apply v0.29.0") {
		t.Fatalf("the last look found an installer: %t; calls %v", held(), f.method.calls)
	}
	got, waits := stillAsked(t, f)
	if now, err := os.Lstat(filepath.Join(f.dataDir, update.RequestName)); err != nil || written != 1 || !os.SameFile(last, now) {
		t.Errorf("the request was put back %d times, want once: %v", written, err)
	}
	if !waits || !got.RequestedAt.Equal(asked.RequestedAt) || got.By != asked.By || readTries(t, f) != "" {
		t.Errorf("%+v waits: %t, counted: %q; want %+v, not counted", got, waits, readTries(t, f), asked)
	}
	if st, _, err := update.LoadStatus(f.dataDir); err != nil || st.Outcome != update.OutcomePackagesBusy || f.unfinished() {
		t.Errorf("status = %+v, %v; unfinished: %t", st, err, f.unfinished())
	}
	if calls := f.method.calls; calls[len(calls)-1] != "start" {
		t.Errorf("calls %v, want the service started in the end", calls)
	}
	release()
	if err := update.RunScheduled(t.Context(), f.updater); err != nil || f.read(t, "installed") != "v0.29.0" {
		t.Errorf("after the installer, Run = %v, and %s is installed", err, f.read(t, "installed"))
	}
	if _, waits = stillAsked(t, f); waits {
		t.Error("the request that was answered still waits")
	}
}

// The run is ended at each step after that look. What was asked for is then installed, or the
// status says that it was cut short, but never neither and never twice.
func TestARequestIsNotLostWhileItIsPutBack(t *testing.T) {
	installed, settled := 0, 0
	for at := 1; ; at++ {
		f, held, release := heldAtTheLastLook(t)
		count := 0
		step := func() {
			if !held() {
				return
			}
			if count++; count == at {
				panic(powerCut{})
			}
		}
		f.updater.Method = steppedMethod{f.method, step}
		cut := cutAt(t, f.updater, step)
		f.updater.Method = f.method
		if !cut {
			break
		}
		if _, waits := stillAsked(t, f); !waits && !f.unfinished() {
			t.Errorf("step %d: the request is gone, and nothing is on record", at)
		}
		release()
		for range 3 { // a run settles what is on record, and one that is asked for installs
			if _, waits := stillAsked(t, f); !waits && !f.unfinished() {
				break
			}
			_ = update.RunScheduled(t.Context(), f.updater)
		}
		applied := 0
		for _, call := range f.method.calls {
			if call == "apply v0.29.0" {
				applied++
			}
		}
		_, waits := stillAsked(t, f)
		st, _, err := update.LoadStatus(f.dataDir)
		switch {
		case err != nil || waits || f.unfinished():
			t.Errorf("step %d: status %+v, %v; the request waits: %t, unfinished: %t", at, st, err, waits, f.unfinished())
		case applied == 1 && f.read(t, "installed") == "v0.29.0":
			installed++
		case applied == 0 && st.Cause == update.CauseCutShort:
			settled++
		default:
			t.Errorf("step %d: installed %d times, status %+v", at, applied, st)
		}
	}
	if installed == 0 || settled == 0 {
		t.Errorf("installed after %d cuts and settled after %d: the test is not cutting where it thinks", installed, settled)
	}
}
