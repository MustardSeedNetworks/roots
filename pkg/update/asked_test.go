// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// The run that finishes a rollback is the older release from the moment that one is on.
func TestTheStatusNamesTheReleaseBeforeARollbackThatWasCutOff(t *testing.T) {
	older := 0
	for at := 1; ; at++ {
		f := keeping(t)
		requestRollback(t, f.dataDir)
		count := 0
		step := func() {
			if !slices.Contains(f.method.calls, "stop") {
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
		if !f.unfinished() {
			continue
		}
		f.updater.Running = afterCut(f, "0.29.0")
		if err := update.RunScheduled(t.Context(), f.updater); err != nil {
			t.Errorf("step %d: Run = %v", at, err)
			continue
		}
		if f.updater.Running == "0.28.0" {
			older++
		}
		if st, _, err := update.LoadStatus(f.dataDir); err != nil || st.Outcome != update.OutcomeReverted || st.From != "0.29.0" || st.To != "0.28.0" {
			t.Errorf("step %d, finished by %s: status %+v, %v; want reverted from 0.29.0 to 0.28.0", at, f.updater.Running, st, err)
		}
	}
	if older == 0 {
		t.Error("the older release finished none: the test is not cutting where it thinks")
	}
}
