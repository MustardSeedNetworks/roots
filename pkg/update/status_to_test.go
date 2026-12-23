// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// The page names the release an attempt was for, whatever became of it.
func TestTheStatusNamesTheReleaseThatIsNotOn(t *testing.T) {
	run := func(f *fixture) update.Status {
		got, err := f.updater.Run(t.Context())
		return update.StatusFor(time.Now(), f.updater.Running, got, err)
	}
	for name, tc := range map[string]struct {
		outcome update.Outcome
		status  func(*testing.T) update.Status
	}{
		"undone": {update.OutcomeRolledBack, func(t *testing.T) update.Status {
			f := failingUpdate(t)
			return run(f)
		}},
		"held since an administrator rolled it back": {update.OutcomeHeld, func(t *testing.T) update.Status {
			f := updated(t)
			requestRollback(t, f.dataDir)
			if _, err := f.updater.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.updater.Running = "0.28.0"
			return run(f)
		}},
		"cut off and settled": {update.OutcomeRolledBack, func(t *testing.T) update.Status {
			f := beforeUpdate(t)
			cutWhen(t, f, f.unfinished)
			return run(f)
		}},
		"not verified": {update.OutcomeFailed, func(t *testing.T) update.Status {
			f := beforeUpdate(t)
			f.updater.Verifier = fakeFetcher{refuse: map[string]bool{"v0.29.0": true}}
			return run(f)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			st := tc.status(t)
			if st.Outcome != tc.outcome || st.To != "0.29.0" || st.From != "0.28.0" {
				t.Errorf("status %+v, want %s to 0.29.0", st, tc.outcome)
			}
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
