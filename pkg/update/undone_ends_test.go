// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// onRecord is the updater's own record of an undone update, which is what holds it.
func (f *fixture) onRecord(t *testing.T) (undone update.UndoneUpdate, found bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(rollbackDir(f), "undone.json"))
	if errors.Is(err, os.ErrNotExist) {
		return undone, false
	}
	if err == nil {
		err = json.Unmarshal(b, &undone)
	}
	if err != nil {
		t.Fatal(err)
	}
	return undone, true
}

// The moments at which an update is cut off before the new release is on.
var beforeItIsOn = map[string]func(*fixture) bool{
	"while the data is copied": func(f *fixture) bool { return slices.Contains(f.method.calls, "stop") },
	"once the data is copied":  func(f *fixture) bool { return f.unfinished() },
}

func cutBefore(t *testing.T, f *fixture, at func(*fixture) bool) {
	t.Helper()
	f.method.calls = nil
	cutWhen(t, f, func() bool { return at(f) })
}

// settle is the run at the next start. A cut during the copy left it nothing to do.
func settle(t *testing.T, f *fixture) {
	t.Helper()
	if !f.unfinished() {
		return
	}
	_, err := f.updater.Run(t.Context())
	if !errors.Is(err, update.ErrRolledBack) || f.unfinished() {
		t.Fatalf("Run = %v, unfinished = %v; want the cut update settled", err, f.unfinished())
	}
	if st := update.StatusFor(time.Now(), "0.28.0", "", err); st.Cause != update.CauseCutShort {
		t.Errorf("the status has the cause %q", st.Cause)
	}
}

func install(t *testing.T, f *fixture, version string) {
	t.Helper()
	if err := update.SaveRequest(f.dataDir, update.Request{
		Action: update.ActionInstall, Trigger: update.TriggerRequest, Version: version,
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := f.updater.Run(t.Context()); err != nil || got != version {
		t.Fatalf("Run = %q, %v; want %s", got, err, version)
	}
}

func (f *fixture) assertNothingOnRecord(t *testing.T) {
	t.Helper()
	for _, path := range []string{
		filepath.Join(rollbackDir(f), "undone.json"), filepath.Join(rollbackDir(f), "begun.json"),
		filepath.Join(f.dataDir, update.UndoneName),
	} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is there: %v", filepath.Base(path), err)
		}
	}
}

func TestTheSecondCutInARowHolds(t *testing.T) {
	for name, at := range beforeItIsOn {
		t.Run(name, func(t *testing.T) {
			f := beforeUpdate(t)
			cutBefore(t, f, at)
			settle(t, f)
			wantUndone(t, f, "0.28.0", "")

			cutBefore(t, f, at) // it is tried again
			settle(t, f)
			got := wantUndone(t, f, "0.28.0", "0.29.0")
			if got.Cause != update.CauseCutShort || !strings.Contains(got.Reason, "twice in a row") {
				t.Errorf("shown %+v", got)
			}
			f.method.calls = nil
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) || f.replacedSomething() {
				t.Errorf("the run after two cuts = %v with calls %v, want ErrHeld", err, f.method.calls)
			}
			install(t, f, "0.29.0")
			f.assertNothingOnRecord(t)
		})
	}
}

// Windows undoes an installation that was cut off instead of installing the new release,
// and the release from before that works with the data meanwhile. That is not the new
// release's fault, unless it goes on.
func TestAnEarlierInstallationInTheWayHoldsOnlyTheSecondTime(t *testing.T) {
	f := beforeUpdate(t)
	fails := func() string {
		t.Helper()
		f.method.applyErr = fmt.Errorf("%w: exit status 1603", update.ErrEarlierUndone)
		_, err := f.updater.Run(t.Context())
		if !errors.Is(err, update.ErrRolledBack) || f.unfinished() {
			t.Fatalf("Run = %v, unfinished = %v; want it undone", err, f.unfinished())
		}
		for name, want := range map[string]string{"installed": "v0.28.0", "widget.db": "results"} {
			if got, err := os.ReadFile(filepath.Join(f.dataDir, name)); err != nil || string(got) != want {
				t.Errorf("%s has %q (%v), want %q from before the update", name, got, err, want)
			}
		}
		st := update.StatusFor(time.Now(), "0.28.0", "", err)
		if st.Outcome != update.OutcomeRolledBack || st.Cause != update.CauseCutShort || !strings.Contains(st.Error, "undid an earlier installation") {
			t.Errorf("status %+v", st)
		}
		return st.Error
	}
	const again = "the next update tries it again"
	if said := fails(); !strings.Contains(said, again) {
		t.Errorf("the first time it says %q", said)
	}
	wantUndone(t, f, "0.28.0", "")

	if said := fails(); strings.Contains(said, again) {
		t.Errorf("the second time it says %q", said)
	}
	wantUndone(t, f, "0.28.0", "0.29.0")
	f.method.applyErr = nil
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
		t.Errorf("the run after two = %v, want ErrHeld", err)
	}
	install(t, f, "0.29.0")
	f.assertNothingOnRecord(t)
}

func TestTheNextUpdateInstallsWhatAnEarlierInstallationWasInTheWayOf(t *testing.T) {
	f := beforeUpdate(t)
	f.method.applyErr = update.ErrEarlierUndone
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v", err)
	}
	f.method.applyErr = nil
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("the next Run = %q, %v; want 0.29.0", got, err)
	}
	f.assertNothingOnRecord(t)
}

// Trying a held release again on request changes nothing about why it is held, even
// if that is cut off twice.
func TestCutsOfAHeldReleaseKeepItsReason(t *testing.T) {
	f := undone(t)
	before := wantUndone(t, f, "0.28.0", "0.29.0")
	for range 2 {
		if err := update.SaveRequest(f.dataDir, update.Request{
			Action: update.ActionInstall, Trigger: update.TriggerRequest, Version: "0.29.0",
		}); err != nil {
			t.Fatal(err)
		}
		cutBefore(t, f, beforeItIsOn["while the data is copied"])
		if got := wantUndone(t, f, "0.28.0", "0.29.0"); got != before {
			t.Errorf("shown %+v, want %+v", got, before)
		}
		if got, _ := f.onRecord(t); got != before {
			t.Errorf("on record %+v, want %+v", got, before)
		}
	}
}

func TestANewerReleaseIsInstalledAfterTwoCuts(t *testing.T) {
	f := beforeUpdate(t)
	for range 2 {
		cutBefore(t, f, (*fixture).unfinished)
		settle(t, f)
	}
	f.updater.Source = fakeSource{latest: "v0.30.0"}
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.30.0" {
		t.Fatalf("Run = %q, %v; want 0.30.0", got, err)
	}
	f.assertNothingOnRecord(t)
}

// The ways an update ends by itself after it began and before anything is replaced.
var endsEarly = map[string]func(*testing.T, *fixture){
	"the service does not stop": func(_ *testing.T, f *fixture) { f.method.failStop = f.method.stops + 1 },
	"the data cannot be copied": func(t *testing.T, f *fixture) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("the mode does not keep this account out")
		}
		if err := os.WriteFile(filepath.Join(f.dataDir, "unreadable"), nil, 0); err != nil {
			t.Fatal(err)
		}
	},
}

// An update that ends early takes back what it recorded itself, and no more. That
// goes for the first one after the hold and for one that follows a cut.
func TestAnUpdateThatEndsEarlyLeavesTheHoldOfAnother(t *testing.T) {
	for name, broken := range endsEarly {
		for cuts := range 2 {
			t.Run(fmt.Sprintf("%s, after %d cuts", name, cuts), func(t *testing.T) {
				f := failingUpdate(t)
				if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
					t.Fatalf("Run = %v, want 0.29.0 undone", err)
				}
				before := wantUndone(t, f, "0.28.0", "0.29.0")
				f.updater.Source = fakeSource{latest: "v0.30.0"}
				for range cuts {
					cutBefore(t, f, beforeItIsOn["while the data is copied"])
				}
				broken(t, f)
				if _, err := f.updater.Run(t.Context()); err == nil || f.unfinished() {
					t.Fatalf("Run = %v, want it to end before anything was replaced", err)
				}
				if got := wantUndone(t, f, "0.28.0", "0.29.0"); got != before {
					t.Errorf("shown %+v, want %+v", got, before)
				}
				if _, err := os.Lstat(filepath.Join(rollbackDir(f), "begun.json")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("it is still on record as begun: %v", err)
				}
				f.updater.Source = fakeSource{latest: "v0.29.0"}
				if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
					t.Errorf("Run = %v, want 0.29.0 held", err)
				}
			})
		}
	}
}

func TestCutsThatAreNotInARowDoNotHold(t *testing.T) {
	at := beforeItIsOn["while the data is copied"]
	t.Run("of two releases", func(t *testing.T) {
		f := beforeUpdate(t)
		for _, latest := range []string{"v0.29.0", "v0.30.0", "v0.29.0"} {
			f.updater.Source = fakeSource{latest: latest}
			cutBefore(t, f, at)
			wantUndone(t, f, "0.28.0", "")
		}
	})
	t.Run("with an update between them", func(t *testing.T) {
		f := beforeUpdate(t)
		cutBefore(t, f, at)
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.assertNothingOnRecord(t)
	})
	for name, broken := range endsEarly {
		t.Run("with one between them that ended by itself, "+name, func(t *testing.T) {
			f := beforeUpdate(t)
			cutBefore(t, f, at)
			broken(t, f)
			f.method.calls = nil
			if _, err := f.updater.Run(t.Context()); err == nil || f.unfinished() || slices.Contains(f.method.calls, "apply v0.29.0") {
				t.Fatalf("Run = %v, want it to end before anything was replaced", err)
			}
			f.assertNothingOnRecord(t)
		})
	}
	t.Run("of the run that settles the first", func(t *testing.T) {
		cuts := 0
		for at := 1; ; at++ {
			f := beforeUpdate(t)
			cutBefore(t, f, (*fixture).unfinished)
			steps := 0
			if !cutAt(t, f.updater, func() {
				if steps++; steps == at {
					panic(powerCut{})
				}
			}) {
				break
			}
			cuts++
			settle(t, f)
			wantUndone(t, f, "0.28.0", "")
			if _, held := f.onRecord(t); held {
				t.Errorf("cut at step %d: one update is held", at)
			}
		}
		if cuts == 0 {
			t.Error("nothing was cut")
		}
	})
}

// The undoing is refused, because the data the new release saved cannot be kept.
// The next run finds that release healthy and keeps it.
func TestAReleaseThatIsKeptAfterAllIsNotHeld(t *testing.T) {
	f := beforeUpdate(t)
	f.healthy = func(version string) bool {
		if version == "0.29.0" {
			f.method.restarts++
		}
		return true
	}
	update.SetFault(f.updater, fullDisk("current"))
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, errDiskFull) || !f.unfinished() {
		t.Fatalf("Run = %v, want the undoing refused", err)
	}
	if _, found := f.onRecord(t); !found {
		t.Fatal("the failure is not on record")
	}
	wantUndone(t, f, "0.28.0", "") // nothing was undone
	update.SetFault(f.updater, nil)
	f.healthy = func(string) bool { return true }
	f.updater.Running = "0.29.0"
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("Run = %q, %v; want 0.29.0 kept", got, err)
	}
	f.assertNothingOnRecord(t)
}

// Someone installs a release while an undoing is not finished. The record ends if
// that is the undone one or a later one, and the page's copy follows the record,
// whatever the data that is live now has in it.
func TestTheRecordAfterAnInstallByHand(t *testing.T) {
	for version, held := range map[string]bool{"0.28.5": true, "0.29.0": false, "0.30.0": false} {
		for name, copied := range map[string]string{
			"no copy": "", "an older copy": `{"version":"0.27.9","at":"2026-01-02T03:04:05Z","reason":"old","cause":"failed"}`,
		} {
			t.Run(version+", "+name, func(t *testing.T) {
				f := undoneUnseen(t)
				before, _ := f.onRecord(t)
				f.installByHand(t, version, "saved")
				f.healthy = func(string) bool { return true }
				page := filepath.Join(f.dataDir, update.UndoneName)
				if err := os.Remove(page); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				if copied != "" {
					writeFile(t, page, copied)
				}
				if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) || f.unfinished() {
					t.Fatalf("Run = %v, want the attempt ended", err)
				}
				if !held {
					f.assertNothingOnRecord(t)
					return
				}
				if got := wantUndone(t, f, version, "0.29.0"); got != before {
					t.Errorf("the page has %+v, want %+v", got, before)
				}
			})
		}
	}
}

// The two records can name two releases. The one that is passed goes alone.
func TestOnlyThePassedRecordGoes(t *testing.T) {
	f := undoneUnseen(t)
	before, _ := f.onRecord(t)
	begun := filepath.Join(rollbackDir(f), "begun.json")
	writeFile(t, begun, `{"version":"0.28.5"}`)
	f.installByHand(t, "0.28.5", "saved")
	f.healthy = func(string) bool { return true }
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) {
		t.Fatalf("Run = %v, want the attempt ended", err)
	}
	if got := wantUndone(t, f, "0.28.5", "0.29.0"); got != before {
		t.Errorf("shown %+v, want %+v", got, before)
	}
	if _, err := os.Lstat(begun); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("0.28.5 is still on record as begun: %v", err)
	}
}

// A release that was undone once and then installed by hand is not held a second
// time when it is rolled back and that hold is gone.
func TestARollbackFindsNoOldRecord(t *testing.T) {
	f := beforeUpdate(t)
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.updater.Running = "0.29.0"
	writeFile(t, filepath.Join(rollbackDir(f), "undone.json"),
		`{"version":"0.29.0","at":"2026-01-02T03:04:05Z","reason":"old","cause":"failed"}`)
	requestRollback(t, f.dataDir)
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.assertNothingOnRecord(t)
}

// cutWithoutService is an update to 0.29.0 that is cut off before that is on, and after
// which 0.28.0 is still there and does not come up until its package has gone on again.
func cutWithoutService(t *testing.T, f *fixture) {
	t.Helper()
	cutBefore(t, f, beforeItIsOn["once the data is copied"])
	f.healthy = func(string) bool { return slices.Contains(f.method.calls, "reapply v0.28.0") }
	f.method.calls = nil
}

func TestACutBeforeTheReleaseIsOnHoldsOnlyTheSecondTime(t *testing.T) {
	f := beforeUpdate(t)
	cutWithoutService(t, f)
	settle(t, f)
	if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v0.28.0 results" {
		t.Errorf("there is %q", got)
	}
	wantUndone(t, f, "0.28.0", "")

	cutWithoutService(t, f) // it is tried again
	settle(t, f)
	if got := wantUndone(t, f, "0.28.0", "0.29.0"); got.Cause != update.CauseCutShort || !strings.Contains(got.Reason, "twice in a row") {
		t.Errorf("shown %+v", got)
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
		t.Errorf("the run after two cuts = %v, want ErrHeld", err)
	}
	install(t, f, "0.29.0")
	f.assertNothingOnRecord(t)
}

func TestTheNextRunInstallsAfterACutBeforeTheReleaseIsOn(t *testing.T) {
	f := beforeUpdate(t)
	cutWithoutService(t, f)
	settle(t, f)
	f.healthy = func(string) bool { return true }
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("the next Run = %q, %v; want 0.29.0", got, err)
	}
	f.assertNothingOnRecord(t)
}

// Where the release may have been on, or that cannot be told, one failure holds it.
func TestACutHoldsAReleaseThatMayHaveBeenOn(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T, *fixture){
		"it is installed and does not come up": func(t *testing.T, f *fixture) {
			cutWhen(t, f, func() bool { return slices.Contains(f.method.calls, "apply v0.29.0") })
			f.updater.Running = "0.29.0"
			f.healthy = func(version string) bool { return version != "0.29.0" }
		},
		"it had begun to serve": func(t *testing.T, f *fixture) {
			cutWithoutService(t, f)
			removeMark(t, f)
			writeFile(t, filepath.Join(f.workFolder(t), "served.json"), "{}")
		},
		"the installed program does not answer": func(t *testing.T, f *fixture) {
			cutWithoutService(t, f)
			removeMark(t, f)
			update.SetInstalled(f.updater, func() (string, error) { return "", errors.New("it does not run") })
		},
		"another program is installed than the one that runs": func(t *testing.T, f *fixture) {
			cutWithoutService(t, f)
			removeMark(t, f)
			update.SetInstalled(f.updater, func() (string, error) { return "0.29.0", nil })
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := beforeUpdate(t)
			prepare(t, f)
			_, err := f.updater.Run(t.Context())
			if st := update.StatusFor(time.Now(), "0.28.0", "", err); st.Outcome != update.OutcomeRolledBack || st.Cause != update.CauseFailed {
				t.Errorf("status %+v", st)
			}
			f.updater.Running = "0.28.0"
			if got := wantHeld(t, f, true); got.Cause != update.CauseFailed {
				t.Errorf("held for %q", got.Cause)
			}
		})
	}
}

// The release was on and failed, and the undoing is cut off too, with the data and 0.28.0
// back already. That 0.28.0 is there again does not make the failure a cut, even if a full
// disk kept the failure from being recorded.
func TestAnUndoingThatIsCutOffKeepsTheFailure(t *testing.T) {
	for name, recorded := range map[string]bool{"on record": true, "not on record": false} {
		t.Run(name, func(t *testing.T) {
			f := failingUpdate(t)
			cutWhen(t, f, func() bool { return slices.Contains(f.method.calls, "reapply v0.28.0") })
			if !recorded {
				if err := os.Remove(filepath.Join(rollbackDir(f), "undone.json")); err != nil {
					t.Fatal(err)
				}
			}
			f.method.calls = nil
			f.healthy = func(string) bool { return slices.Contains(f.method.calls, "reapply v0.28.0") }
			_, err := f.updater.Run(t.Context())
			if st := update.StatusFor(time.Now(), "0.28.0", "", err); st.Outcome != update.OutcomeRolledBack || st.Cause != update.CauseFailed {
				t.Errorf("status %+v", st)
			}
			if got := wantHeld(t, f, true); got.Cause != update.CauseFailed {
				t.Errorf("held for %q", got.Cause)
			}
		})
	}
}

// The release from before is back and does not come up: that is no success, and it stays
// unfinished. It does not hold a release that was never on.
func TestACutUpdateIsNotUndoneUntilTheOldReleaseComesUp(t *testing.T) {
	f := beforeUpdate(t)
	cutWithoutService(t, f)
	f.healthy = func(string) bool { return false }
	for run := range 2 {
		got, err := f.updater.Run(t.Context())
		st := update.StatusFor(time.Now(), "0.28.0", got, err)
		if st.Outcome != update.OutcomeFailed || !strings.Contains(st.Error, "0.28.0") || !f.unfinished() {
			t.Errorf("run %d: status %+v, unfinished = %v", run, st, f.unfinished())
		}
		if run == 0 && (st.Cause != update.CauseCutShort || !strings.Contains(st.Error, "could not be confirmed to run")) {
			t.Errorf("status %+v", st)
		}
		if _, held := f.onRecord(t); held {
			t.Errorf("run %d: 0.29.0 is held", run)
		}
	}
	f.healthy = func(string) bool { return true }
	settle(t, f)
	wantUndone(t, f, "0.28.0", "")
}
