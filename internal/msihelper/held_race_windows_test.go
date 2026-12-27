// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"sync"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/servicestop"
)

// The installer sets the start type at its end, while an updater disables the service for
// an update of its own. Whichever comes last, a disabled service has its record.
func TestAnInstallerSetsTheStartTypeWhileAnUpdaterDisables(t *testing.T) {
	name, _ := serviceTest(t, "runs", startAuto)
	t.Cleanup(func() { _ = keptsettings.DropHeldOff(name) })
	disabled := 0
	for round := range 200 {
		onHost(t, name, func(h windowsHost) error { return h.setStart(startAuto, false) })
		var both sync.WaitGroup
		for _, do := range []func(h host) error{
			func(h host) error {
				// At once it is mostly the first. The updater takes a while until it writes, so
				// every other time this one begins later and later.
				if round%2 == 1 {
					time.Sleep(time.Duration(round%40) * 500 * time.Microsecond)
				}
				return h.setStart(startAuto, false)
			},
			func(h host) error { _, err := servicestop.Disable(h.(windowsHost).svc, false); return err },
		} {
			both.Go(func() {
				if err := withHost(name, do); err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
		record, err := keptsettings.HeldOff(name)
		if err != nil {
			t.Fatal(err)
		}
		off := isDisabled(t, name)
		if off {
			disabled++
		}
		if off != (record != nil) {
			t.Fatalf("round %d: disabled %t, record %+v", round, off, record)
		}
	}
	if t.Logf("disabled at the end of %d of 200 rounds", disabled); disabled == 0 || disabled == 200 {
		t.Error("always the same one came last, so this shows nothing")
	}
}
