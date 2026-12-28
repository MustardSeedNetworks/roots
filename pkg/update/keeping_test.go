// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// onceOn cuts an update off when it is on and its way back is not kept yet.
func onceOn(t *testing.T) (f *fixture, folder string) {
	t.Helper()
	f = beforeUpdate(t)
	place := ownPlace(t, f.dataDir)
	var found []string
	if !cutAt(t, f.updater, func() {
		if found, _ = filepath.Glob(filepath.Join(place, ".widget-update-*", "keeping.json")); found != nil {
			panic(powerCut{})
		}
	}) {
		t.Fatal("the update was not cut short")
	}
	return f, filepath.Dir(found[0])
}

// Whoever removes the product then needs to finish nothing: the data is whole.
func TestARemovalDoesNotWaitForTheWayBack(t *testing.T) {
	f, _ := onceOn(t)
	if !f.unfinished() {
		t.Error("nothing would finish keeping the way back")
	}
	c := update.CLI{
		Product: f.updater.Product, Running: "0.29.0", DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
	}
	if err := c.RunPrivileged(t.Context(), update.Args{Unfinished: true}); err != nil {
		t.Errorf("--unfinished = %v, want nothing", err)
	}
}

// The older release may be installed by hand before the next run.
func TestAReleaseInstalledBeforeTheWayBackIsKeptStays(t *testing.T) {
	f, folder := onceOn(t)
	f.updater.Running = "0.28.0"
	f.updater.Source = fakeSource{latest: "v0.28.0"}
	calls := len(f.method.calls)
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) {
		t.Fatalf("Run = %v, want ErrSuperseded", err)
	}
	if len(f.method.calls) != calls || f.unfinished() {
		t.Errorf("it did %v, unfinished = %v", f.method.calls[calls:], f.unfinished())
	}
	if _, err := os.Lstat(folder); !errors.Is(err, os.ErrNotExist) || !pointExists(f) {
		t.Errorf("the copy of the data is not where the rollback point belongs (%v)", err)
	}
	if _, offered, err := update.LoadRollbackPoint(f.dataDir, "0.28.0"); err != nil || offered {
		t.Errorf("going back to the release that runs is offered = %v (%v)", offered, err)
	}
}

// What cannot be kept is gone after the run, also if removing it is cut off too.
func TestAWayBackThatCannotBeKeptIsRemoved(t *testing.T) {
	f, folder := onceOn(t)
	if err := os.RemoveAll(filepath.Join(folder, "0.28.0")); err != nil {
		t.Fatal(err)
	}
	f.updater.Running = "0.29.0"
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("Run = %q, %v; the update is on", got, err)
	}
	if left := f.leftovers(t); len(left) != 0 || f.unfinished() {
		t.Errorf("left behind %v, unfinished = %v", left, f.unfinished())
	}

	f, folder = onceOn(t)
	writeFile(t, filepath.Join(folder, "disposable.json"), `{"from":"","to":""}`)
	f.updater.Running = "0.29.0"
	f.updater.Source = fakeSource{latest: "v0.29.0"}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrNotNewer) {
		t.Fatalf("Run = %v, want ErrNotNewer", err)
	}
	if left := f.leftovers(t); !slices.Equal(left, []string{rollbackFolder}) || pointExists(f) {
		t.Errorf("left behind %v, want the record that an update began", left)
	}
}

// A disk that stays full is no reason to try for ever: that would keep every later
// update away, a security fix too.
func TestAFullDiskIsTriedOnceForTheWayBack(t *testing.T) {
	f, folder := onceOn(t)
	update.SetFault(f.updater, fullDisk("point.json"))
	f.updater.Running = "0.29.0"
	f.updater.Source = fakeSource{latest: "v0.30.0"}
	if err := update.RunScheduled(t.Context(), f.updater); err != nil {
		t.Fatalf("the first run = %v; the update is on", err)
	}
	st, _, err := update.LoadStatus(f.dataDir)
	if err != nil || st.Outcome != update.OutcomeInstalled || st.To != "0.29.0" ||
		st.Error != noWayBack+errDiskFull.Error() {
		t.Errorf("status = %+v (%v), want why there is no way back", st, err)
	}
	if len(st.Texts) != 1 || st.Texts[0].Code != "cannot_go_back" || st.Detail != errDiskFull.Error() {
		t.Errorf("the codes are %+v and the detail %q", st.Texts, st.Detail)
	}
	if _, err = os.Lstat(folder); !errors.Is(err, os.ErrNotExist) || f.unfinished() {
		t.Errorf("the folder is still there (%v), unfinished = %v", err, f.unfinished())
	}
	if _, offered, loadErr := update.LoadRollbackPoint(f.dataDir, "0.29.0"); loadErr != nil || offered {
		t.Errorf("going back is offered = %v (%v)", offered, loadErr)
	}
	if err = update.RunScheduled(t.Context(), f.updater); err != nil || f.read(t, "installed") != "v0.30.0" {
		t.Errorf("the next run = %v and %s is on, want 0.30.0", err, f.read(t, "installed"))
	}
}
