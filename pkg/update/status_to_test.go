// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// The page names the release an attempt was for, whatever became of it. With
// LoadUndoneUpdate that also tells a failed release from one that was rolled back.
func TestTheStatusNamesTheReleaseThatIsNotOn(t *testing.T) {
	run := func(f *fixture) update.Status {
		got, err := f.updater.Run(t.Context())
		return update.StatusFor(time.Now(), f.updater.Running, got, err)
	}
	for name, tc := range map[string]struct {
		outcome update.Outcome
		undone  string // what LoadUndoneUpdate names
		status  func(*testing.T) (*fixture, update.Status)
	}{
		"undone": {update.OutcomeRolledBack, "0.29.0", func(t *testing.T) (*fixture, update.Status) {
			f := failingUpdate(t)
			return f, run(f)
		}},
		"held since it was undone": {update.OutcomeHeld, "0.29.0", func(t *testing.T) (*fixture, update.Status) {
			f := undone(t)
			return f, run(f)
		}},
		"held since an administrator rolled it back": {update.OutcomeHeld, "", func(t *testing.T) (*fixture, update.Status) {
			f := undone(t) // the data that comes back is from the time it was held
			f.healthy = func(string) bool { return true }
			install(t, f, "0.29.0")
			f.updater.Running = "0.29.0"
			requestRollback(t, f.dataDir)
			if _, err := f.updater.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.updater.Running = "0.28.0"
			return f, run(f)
		}},
		"cut off and settled": {update.OutcomeRolledBack, "", func(t *testing.T) (*fixture, update.Status) {
			f := beforeUpdate(t)
			cutBefore(t, f, (*fixture).unfinished)
			return f, run(f)
		}},
		"not verified": {update.OutcomeFailed, "", func(t *testing.T) (*fixture, update.Status) {
			f := beforeUpdate(t)
			f.updater.Verifier = fakeFetcher{refuse: map[string]bool{"v0.29.0": true}}
			return f, run(f)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f, st := tc.status(t)
			if st.Outcome != tc.outcome || st.To != "0.29.0" || st.From != "0.28.0" {
				t.Errorf("status %+v, want %s to 0.29.0", st, tc.outcome)
			}
			wantUndone(t, f, "0.28.0", tc.undone)
		})
	}
	t.Run("nothing to say", func(t *testing.T) {
		f := beforeUpdate(t)
		unlock, err := update.NewRunGuard(f.dataDir).Acquire()
		if err != nil {
			t.Fatal(err)
		}
		if st := run(f); st.Outcome != update.OutcomeRunActive || st.To != "" {
			t.Errorf("during a run the status is %+v, want no release that is not on", st)
		}
		unlock()
		if st := run(f); st.Outcome != update.OutcomeInstalled || st.To != "0.29.0" {
			t.Fatalf("status %+v", st)
		}
		f.updater.Running = "0.29.0"
		if st := run(f); st.Outcome != update.OutcomeUpToDate || st.To != "" {
			t.Errorf("the run after has the status %+v, want no release of the run before", st)
		}
		f.updater.Source = fakeSource{err: errNetworkDown}
		if st := run(f); st.Outcome != update.OutcomeFailed || st.To != "" {
			t.Errorf("without knowing a release the status is %+v", st)
		}
	})
}

// A run that waits goes on by itself, so nobody is told to finish it.
func TestAnUpdateThatWaitsWasNotCutShort(t *testing.T) {
	st := update.Status{At: time.Now().Add(-time.Hour), Outcome: update.OutcomeUnsettled, From: "1.2.0", To: "1.3.0"}
	if _, waits := st.Waiting(); waits || !st.CutShort(time.Now()) {
		t.Errorf("one without a word: waits %v, cut short %v", waits, st.CutShort(time.Now()))
	}
	st.Error = "another program is changing packages"
	if why, waits := st.Waiting(); !waits || why != st.Error || st.CutShort(time.Now()) {
		t.Errorf("one that waits: %v, %q, cut short %v", waits, why, st.CutShort(time.Now()))
	}
}
