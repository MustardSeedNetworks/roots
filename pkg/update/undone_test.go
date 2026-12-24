// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// undone is an update to v0.29.0 that failed its health check and was undone.
func undone(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.healthy = func(version string) bool { return version != "0.29.0" }
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the update undone", err)
	}
	f.method.calls = nil
	return f
}

func wantUndone(t *testing.T, f *fixture, running, version string) update.UndoneUpdate {
	t.Helper()
	got, found, err := update.LoadUndoneUpdate(f.dataDir, running)
	if err != nil || found != (version != "") || got.Version != version {
		t.Errorf("shown as undone to %s: %+v, %v, %v; want %q", running, got, found, err, version)
	}
	return got
}

func TestAnUndoneUpdateIsNotInstalledAgainByItself(t *testing.T) {
	f := undone(t)
	shown := wantUndone(t, f, "0.28.0", "0.29.0")
	if !strings.Contains(shown.Reason, "not healthy") || shown.At.IsZero() {
		t.Errorf("shown %+v, want why and when", shown)
	}
	for range 2 {
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) || !strings.Contains(err.Error(), "undone") {
			t.Fatalf("automatic Run = %v, want ErrHeld", err)
		}
	}
	if len(f.method.calls) != 0 {
		t.Errorf("a held run touched the service: %v", f.method.calls)
	}
	wantUndone(t, f, "0.28.0", "0.29.0")
	wantUndone(t, f, "0.29.0", "") // installed by hand
}

func TestAnUndoneUpdateIsInstalledOnRequest(t *testing.T) {
	f := undone(t)
	f.healthy = func(string) bool { return true }
	if err := update.SaveRequest(f.dataDir, update.Request{
		Action: update.ActionInstall, Trigger: update.TriggerRequest, Version: "0.29.0",
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("Run = %q, %v; want 0.29.0", got, err)
	}
	wantUndone(t, f, "0.28.0", "")
}

func TestANewerReleaseIsInstalledAfterAnUndoneUpdate(t *testing.T) {
	for _, newer := range []string{"0.29.1", "0.30.0"} {
		f := undone(t)
		f.updater.Source = fakeSource{latest: "v" + newer}
		if got, err := f.updater.Run(t.Context()); err != nil || got != newer {
			t.Fatalf("Run = %q, %v; want %s", got, err, newer)
		}
		wantUndone(t, f, "0.28.0", "")
	}
}

// A failure before the service was touched says nothing about the release here.
func TestAnUpdateThatNeverBeganIsTriedAgain(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.updater.Verifier = fakeFetcher{refuse: map[string]bool{"v0.29.0": true}}
	if _, err := f.updater.Run(t.Context()); err == nil {
		t.Fatal("Run accepted a download that does not verify")
	}
	wantUndone(t, f, "0.28.0", "")
	f.updater.Verifier = fakeFetcher{}
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Errorf("Run = %q, %v; want 0.29.0", got, err)
	}
}

// Wherever the power goes while an update is undone, the next run finishes that
// and still says why the update failed.
func TestTheReasonOutlivesACutWhileUndoing(t *testing.T) {
	for name, swap := range map[string]func(*update.Updater){
		"in one step": func(*update.Updater) {}, "one by one": update.SetOneByOne,
	} {
		t.Run(name, func(t *testing.T) { cutWhileUndoing(t, swap) })
	}
}

func cutWhileUndoing(t *testing.T, swap func(*update.Updater)) {
	t.Helper()
	cuts, settled := 0, 0
	for at := 1; ; at++ {
		f := newFixture(t, "0.28.0", "v0.29.0")
		swap(f.updater)
		failed := false
		f.healthy = func(version string) bool {
			failed = failed || version == "0.29.0"
			return version != "0.29.0"
		}
		steps := 0
		if !cutAt(t, f.updater, func() {
			if failed {
				if steps++; steps == at {
					panic(powerCut{})
				}
			}
		}) {
			break
		}
		cuts++
		first, _ := f.onRecord(t)
		f.updater.Running = afterCut(f, "0.28.0")
		_, err := f.updater.Run(t.Context())
		if st := update.StatusFor(time.Now(), "0.28.0", "", err); st.Outcome == update.OutcomeRolledBack {
			settled++
			if st.Cause != update.CauseFailed {
				t.Errorf("cut at step %d: the status has the cause %q, want the one of the first run", at, st.Cause)
			}
		}
		f.updater.Running = "0.28.0"
		if got := wantUndone(t, f, "0.28.0", "0.29.0"); !strings.Contains(got.Reason, "not healthy") || got != first {
			t.Errorf("cut at step %d: shown %+v, want the date and the reason of the first run, %+v", at, got, first)
		}
		f.method.calls = nil
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) || slices.Contains(f.method.calls, "stop") {
			t.Errorf("cut at step %d: the run after = %v, calls %v; want ErrHeld", at, err, f.method.calls)
		}
	}
	if cuts < 3 || settled == 0 {
		t.Errorf("only %d cuts were tried and %d settled", cuts, settled)
	}
}

// The last update can still be rolled back, and that ends neither hold. A newer
// release ends both.
func TestAnUndoneUpdateLeavesTheRollbackPoint(t *testing.T) {
	f := updated(t)
	f.updater.Source = fakeSource{latest: "v0.30.0"}
	f.healthy = func(version string) bool { return version != "0.30.0" }
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the update undone", err)
	}
	requestRollback(t, f.dataDir)
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
		t.Fatalf("rollback = %q, %v; want 0.28.0", got, err)
	}
	f.updater.Running = "0.28.0"
	wantUndone(t, f, "0.28.0", "0.30.0")
	for _, latest := range []string{"v0.29.0", "v0.30.0"} {
		f.updater.Source = fakeSource{latest: latest}
		if err := os.Remove(filepath.Join(f.dataDir, update.UndoneName)); err != nil {
			t.Fatal(err)
		}
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
			t.Errorf("Run with %s = %v, want ErrHeld", latest, err)
		}
		wantUndone(t, f, "0.28.0", "0.30.0") // the page shows it again
	}

	f.updater.Source = fakeSource{latest: "v0.31.0"}
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.31.0" {
		t.Fatalf("Run = %q, %v; want 0.31.0", got, err)
	}
	wantUndone(t, f, "0.28.0", "")
	if _, err := os.Lstat(filepath.Join(rollbackDir(f), "undone.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the record is still there: %v", err)
	}
}

// The service can write the copy for the page, so nothing is decided by it.
func TestTheServiceCannotLiftTheHold(t *testing.T) {
	f := undone(t)
	if err := os.Remove(filepath.Join(f.dataDir, update.UndoneName)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
		t.Errorf("Run = %v, want ErrHeld", err)
	}
	wantUndone(t, f, "0.28.0", "0.29.0") // and the page can show it again
}

func TestALongReasonIsShortenedAndCanBeRead(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	health := f.updater.Health
	f.updater.Health = func(ctx context.Context, version string) error {
		if version == "0.29.0" {
			return errors.New(strings.Repeat("<é\x01", 4000))
		}
		return health(ctx, version)
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v", err)
	}
	wantUndone(t, f, "0.28.0", "0.29.0")
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
		t.Errorf("Run = %v, want ErrHeld", err)
	}
}
