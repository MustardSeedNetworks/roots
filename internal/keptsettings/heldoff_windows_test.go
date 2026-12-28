// SPDX-License-Identifier: BUSL-1.1

package keptsettings_test

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
)

func TestHeldOff(t *testing.T) {
	held := ownVendorKey(t) + `\ServiceHeldOff`
	const first, second = "first", "second"
	want := keptsettings.Start{Type: windows.SERVICE_DEMAND_START, Delayed: true, Installer: true}
	if start, err := keptsettings.HeldOff(first); start != nil || err != nil {
		t.Errorf("before any record: %+v, %v", start, err)
	}
	for _, service := range []string{first, second} {
		if err := keptsettings.HoldOff(service, want); err != nil {
			t.Fatal(err)
		}
	}
	if err := keptsettings.DropHeldOff(second); err != nil {
		t.Fatal(err)
	}
	if start, err := keptsettings.HeldOff(first); err != nil || start == nil || *start != want {
		t.Errorf("HeldOff = %+v, %v; want %+v", start, err, want)
	}

	key, err := registry.OpenKey(registry.LOCAL_MACHINE, held, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	// 0 and 1 are for drivers, and 4 is disabled, which nobody puts back.
	for _, damaged := range []string{"", "{", "{}", `{"type":1}`, `{"type":4}`} {
		if err = key.SetBinaryValue(first, []byte(damaged)); err != nil {
			t.Fatal(err)
		}
		if start, err := keptsettings.HeldOff(first); start != nil || err == nil || !strings.Contains(err.Error(), "ServiceHeldOff") {
			t.Errorf("with %q: %+v, %v", damaged, start, err)
		}
	}
	if err = key.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = keptsettings.DropHeldOff(first); err != nil {
			t.Fatal(err)
		}
	}
}

// The products share the key, so the last record of one must not take the key from under
// the first record of another.
func TestOneProductsLastRecordLeavesTheOthersAlone(t *testing.T) {
	ownVendorKey(t)
	const mine, other = "mine", "other"
	record := keptsettings.Start{Type: windows.SERVICE_DEMAND_START}
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if err := errors.Join(keptsettings.HoldOff(other, record), keptsettings.DropHeldOff(other)); err != nil {
				done <- err
				return
			}
		}
	}()
	for i := range 300 {
		if err := keptsettings.HoldOff(mine, record); err != nil {
			t.Fatalf("try %d: HoldOff = %v", i, err)
		}
		if start, err := keptsettings.HeldOff(mine); err != nil || start == nil {
			t.Fatalf("try %d: the record is gone: %+v, %v", i, start, err)
		}
		if err := keptsettings.DropHeldOff(mine); err != nil {
			t.Fatalf("try %d: DropHeldOff = %v", i, err)
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Errorf("the other product: %v", err)
	}
}
