// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// wantCause compares the status that [update.RunScheduled] saved and the record of the
// undone release with want. Without one there is no such record.
func wantCause(t *testing.T, f *fixture, want update.Cause) {
	t.Helper()
	st, _, err := update.LoadStatus(f.dataDir)
	if err != nil || st.Cause != want || want != "" && st.To != "0.29.0" {
		t.Errorf("the status has the cause %q to %q (%v), want %q to 0.29.0", st.Cause, st.To, err, want)
	}
	undone, _, err := update.LoadUndoneUpdate(f.dataDir, "0.28.0")
	if err != nil || undone.Cause != want {
		t.Errorf("the undone release has the cause %q (%v), want %q", undone.Cause, err, want)
	}
}

func TestTheCauseOfAStatusThatIsRead(t *testing.T) {
	for name, tc := range map[string]struct {
		outcome, cause string
		want           update.Cause
	}{
		"known":                         {"rolled_back", `,"cause":"start_limit"`, update.CauseStartLimit},
		"known, not undone":             {"failed", `,"cause":"start_silent"`, update.CauseStartSilent},
		"of an update that was cut off": {"rolled_back", `,"cause":"cut_short"`, update.CauseCutShort},
		"of a newer release":            {"rolled_back", `,"cause":"disk_full"`, update.CauseFailed},
		"none, as earlier ones save it": {"rolled_back", "", update.CauseFailed},
		"none, not undone":              {"failed", "", update.CauseFailed},
		"nothing failed":                {"held", "", ""},
		"nothing failed, but one":       {"installed", `,"cause":"start_limit"`, ""},
	} {
		dir := t.TempDir()
		text := `{"at":"2026-12-23T03:00:00Z","outcome":"` + tc.outcome + `","from":"0.28.0"` + tc.cause + "}"
		if err := os.WriteFile(filepath.Join(dir, update.StatusName), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if st, _, err := update.LoadStatus(dir); err != nil || st.Cause != tc.want {
			t.Errorf("%s: %q, %v; want %q", name, st.Cause, err, tc.want)
		}
	}
}

// The release that an update goes back to may be one that does not know the field,
// and it is the one that reads the status of an update that was cut short.
func TestTheUsualCauseIsNotWritten(t *testing.T) {
	dir := t.TempDir()
	if err := update.SaveStatus(dir, update.StatusFor(time.Now(), "0.28.0", "", update.ErrRolledBack)); err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(filepath.Join(dir, update.StatusName)); err != nil || strings.Contains(string(text), "cause") {
		t.Errorf("saved %s, %v", text, err)
	}
}

// What goes wrong with the previous release afterwards is not why the update failed.
func TestTheCauseIsTheUpdatesOwn(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		f.updater.HealthTimeout = time.Minute
		f.updater.Health = func(_ context.Context, version string) error {
			if version == "0.28.0" {
				return startingAt("step", time.Since(began))
			}
			return errors.New("no answer")
		}
		_, err := f.updater.Run(t.Context())
		if err == nil || !strings.Contains(err.Error(), "not done with its start") {
			t.Fatalf("Run = %v, want the previous release to reach the limit", err)
		}
		if st := update.StatusFor(time.Now(), "0.28.0", "", err); st.Outcome != update.OutcomeFailed || st.Cause != update.CauseFailed {
			t.Errorf("status %+v, want the cause of the update", st)
		}
	})
}

// A run that only finishes the undoing still knows the cause.
func TestTheCauseOutlivesACutWhileUndoing(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		f.updater.HealthTimeout = time.Minute
		f.updater.Health = func(_ context.Context, version string) error {
			if version == "0.28.0" {
				return nil
			}
			if time.Since(began) < 40*time.Minute {
				return startingAt("step", time.Since(began))
			}
			return errors.New("no answer")
		}
		if !cutAt(t, f.updater, func() {
			if time.Since(began) >= update.StartLimit {
				panic(powerCut{})
			}
		}) {
			t.Fatal("nothing was cut")
		}
		time.Sleep(time.Hour)
		f.updater.Running = "0.29.0"
		if err := update.RunScheduled(t.Context(), f.updater); !errors.Is(err, update.ErrRolledBack) {
			t.Fatalf("Run = %v, want the undoing finished", err)
		}
		wantCause(t, f, update.CauseStartLimit)
	})
}
