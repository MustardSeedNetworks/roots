// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"testing"

	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/servicestop"
)

// The record is there before the service is disabled. Somebody who asks for the status in
// that moment must not take it away, or the disabled service counts as the operator's choice.
func TestALookBeforeTheServiceIsDisabledLeavesTheRecord(t *testing.T) {
	name, _ := serviceTest(t, "runs", startAuto)
	if err := keptsettings.HoldOff(name, keptsettings.Start{Type: mgr.StartAutomatic, Delayed: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keptsettings.DropHeldOff(name) })
	onHost(t, name, func(h windowsHost) error {
		held, err := servicestop.Held(h.svc)
		if held != nil {
			t.Errorf("it counts as disabled: %+v", held)
		}
		return err
	})
	if start, err := keptsettings.HeldOff(name); start == nil || err != nil {
		t.Errorf("after the look the record is %+v, %v", start, err)
	}
}
