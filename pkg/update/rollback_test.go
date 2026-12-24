// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/release"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// updated is a fixture that updated 0.28.0 to 0.29.0 and then saved new
// results, and now runs 0.29.0.
func updated(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, "0.28.0", "v0.29.0")
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.dataDir, "widget.db"), []byte("migrated"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.updater.Running = "0.29.0"
	f.method.calls = nil
	return f
}

func requestRollback(t *testing.T, dir string) {
	t.Helper()
	point, found, err := update.LoadRollbackPoint(dir)
	if err != nil || !found {
		point.Version = "0.28.0"
	}
	if err := update.SaveRequest(dir, update.Request{
		Action: update.ActionRollback, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "admin",
		Version: point.Version,
	}); err != nil {
		t.Fatal(err)
	}
}

func rollbackDir(f *fixture) string {
	return filepath.Join(filepath.Dir(f.dataDir), ".widget-rollback")
}

// An administrator's rollback restores the previous release with the state
// it last ran on, without a network request, and holds the release it
// replaced from the next automatic run.
func TestRollbackRestoresThePreviousRelease(t *testing.T) {
	f := updated(t)
	lookups := 0
	f.updater.Source = fakeSource{latest: "v0.29.0", lookups: &lookups}
	requestRollback(t, f.dataDir)

	got, err := f.updater.Run(t.Context())
	if err != nil || got != "0.28.0" {
		t.Fatalf("Run = %q, %v; want 0.28.0", got, err)
	}
	if want := []string{"stop", "reapply v0.28.0", "start"}; !slices.Equal(f.method.calls, want) {
		t.Fatalf("calls = %v; want %v", f.method.calls, want)
	}
	if lookups != 0 {
		t.Fatalf("the rollback looked up the source %d times", lookups)
	}
	if got := f.read(t, "widget.db"); got != "results" {
		t.Fatalf("widget.db after rollback = %q; want the state from before the update", got)
	}
	if _, found, err := update.LoadRollbackPoint(f.dataDir); found || err != nil {
		t.Fatalf("the rollback is still offered: %v, %v", found, err)
	}
	if _, pending, _ := update.PendingRequest(f.dataDir); pending {
		t.Fatal("the rollback request was not taken")
	}
	if st := update.StatusFor(time.Now(), "0.29.0", got, err); st.Outcome != update.OutcomeReverted {
		t.Fatalf("status = %+v; want reverted", st)
	}

	// The release it replaced is held from an automatic run...
	f.updater.Running = "0.28.0"
	f.method.calls = nil
	if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
		t.Fatalf("automatic Run after rollback = %v; want ErrHeld", err)
	}
	if st := update.StatusFor(time.Now(), "0.28.0", "", err); st.Outcome != update.OutcomeHeld {
		t.Fatalf("status = %+v; want held", st)
	}
	if len(f.method.calls) != 0 {
		t.Fatalf("a held run touched the service: %v", f.method.calls)
	}
	// ...and from an automatic run kept as a request, in the file format
	// before the trigger too, which does not say who asked...
	for _, kept := range []string{
		`{"action":"install","trigger":"automatic","requestedAt":"2026-12-22T03:00:00Z","by":"widget (scheduled)","version":"0.29.0"}`,
		`{"action":"install","requestedAt":"2026-12-22T03:00:00Z","by":"widget (scheduled)"}`,
	} {
		writeFile(t, filepath.Join(f.dataDir, update.RequestName), kept)
		if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
			t.Fatalf("Run on the kept request %s = %v; want ErrHeld", kept, err)
		}
		if _, pending, pendErr := update.PendingRequest(f.dataDir); pending || pendErr != nil {
			t.Fatalf("the held request is still waiting: %v, %v", pending, pendErr)
		}
	}
	// ...a second rollback has nothing to restore...
	requestRollback(t, f.dataDir)
	if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrNoRollbackPoint) {
		t.Fatalf("second rollback = %v; want ErrNoRollbackPoint", err)
	}
	// ...and an explicit install request installs it again.
	if err = update.SaveRequest(f.dataDir, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got, err = f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("requested Run after rollback = %q, %v; want 0.29.0", got, err)
	}
}

// A rollback refuses before touching anything when there is nothing it can
// trust to restore.
func TestRollbackRefusesBeforeTouchingAnything(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, *fixture)
		wantIs  error
		wantErr string
	}{
		{
			name: "no update kept",
			prepare: func(t *testing.T, f *fixture) {
				if err := os.RemoveAll(rollbackDir(f)); err != nil {
					t.Fatal(err)
				}
			},
			wantIs: update.ErrNoRollbackPoint,
		},
		{
			name:    "another version is running",
			prepare: func(_ *testing.T, f *fixture) { f.updater.Running = "0.30.0" },
			wantIs:  update.ErrNoRollbackPoint,
		},
		{
			name: "kept artifact altered",
			prepare: func(t *testing.T, f *fixture) {
				path := filepath.Join(rollbackDir(f), "previous", "widget_0.28.0_amd64.deb")
				if err := os.WriteFile(path, []byte("v0.27.0"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantIs: release.ErrVerification,
		},
		{
			name: "kept forward artifact refused",
			prepare: func(_ *testing.T, f *fixture) {
				f.updater.Verifier = fakeFetcher{refuse: map[string]bool{"v0.29.0": true}}
			},
			wantIs: release.ErrVerification,
		},
		{
			name: "state copy missing",
			prepare: func(t *testing.T, f *fixture) {
				if err := os.RemoveAll(filepath.Join(rollbackDir(f), "state")); err != nil {
					t.Fatal(err)
				}
			},
			wantIs: update.ErrNoRollbackPoint,
		},
		{
			name: "settings unreadable",
			prepare: func(t *testing.T, f *fixture) {
				writeFile(t, filepath.Join(f.dataDir, update.SettingsName), `{"mode":"sometimes"}`)
			},
			wantIs: update.ErrMode,
		},
		{
			name: "directory others can write",
			prepare: func(t *testing.T, f *fixture) {
				letAnyoneWrite(t, rollbackDir(f))
			},
			wantErr: "is not a directory only ",
		},
		{
			name: "a run is active",
			prepare: func(t *testing.T, f *fixture) {
				unlock, err := update.NewRunGuard(f.dataDir).Acquire()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(unlock)
			},
			wantIs: update.ErrRollbackRefused,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := updated(t)
			requestRollback(t, f.dataDir)
			tc.prepare(t, f)

			_, err := f.updater.Run(t.Context())
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("Run = %v; want %v %q", err, tc.wantIs, tc.wantErr)
			}
			// The page offers what is published, so nothing that cannot be done.
			if _, offered, _ := update.LoadRollbackPoint(f.dataDir); offered == errors.Is(err, update.ErrNoRollbackPoint) {
				t.Errorf("offered = %v after %v", offered, err)
			}
			if len(f.method.calls) != 0 {
				t.Fatalf("calls = %v; want none", f.method.calls)
			}
			if got := f.read(t, "widget.db"); got != "migrated" {
				t.Fatalf("widget.db = %q; want it untouched", got)
			}
		})
	}
}

// refusedAt runs a rollback to version that was asked for ago.
func refusedAt(ago time.Duration, version string) func(*testing.T, *fixture) {
	return func(t *testing.T, f *fixture) {
		if err := update.SaveRequest(f.dataDir, update.Request{
			Action: update.ActionRollback, Trigger: update.TriggerRequest, By: "admin", Version: version,
			RequestedAt: time.Now().Add(ago),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRollbackRefused) {
			t.Fatalf("Run = %v; want ErrRollbackRefused", err)
		}
	}
}

// An install that waited for a run is raised as it was asked for.
func TestRaiseRequestRaisesAnInstall(t *testing.T) {
	dir := t.TempDir()
	if _, raised, err := update.RaiseRequest(dir, "1.2.0"); raised || err != nil {
		t.Fatalf("with none waiting = %v, %v", raised, err)
	}
	asked := time.Now().Add(-time.Hour).UTC()
	want := update.Request{
		Action: update.ActionInstall, Trigger: update.TriggerAutomatic, RequestedAt: asked, By: "x", Version: "1.3.0",
	}
	if err := update.SaveRequest(dir, want); err != nil {
		t.Fatal(err)
	}
	req, raised, err := update.RaiseRequest(dir, "1.2.0")
	saved, _, loadErr := update.PendingRequest(dir)
	if err != nil || loadErr != nil || !raised || !req.RequestedAt.After(asked) || saved != req {
		t.Fatalf("RaiseRequest = %+v, %v, %v; saved %+v (%v)", req, raised, err, saved, loadErr)
	}
	want.RequestedAt = req.RequestedAt
	if req != want {
		t.Errorf("request = %+v; want only the time changed from %+v", req, want)
	}
}

// If nothing on the host starts the verb, the service drops the rollback and says
// so. What the verb would still take stays, and an install may wait.
func TestDropExpiredRollback(t *testing.T) {
	unsettled := update.Status{At: time.Now().UTC(), Outcome: update.OutcomeUnsettled, From: "0.28.0", To: "0.29.0"}
	for name, tt := range map[string]struct {
		action  update.Action
		ago     time.Duration
		last    *update.Status
		dropped bool
		want    update.Outcome
	}{
		"a rollback nothing took":       {update.ActionRollback, -6 * time.Minute, nil, true, update.OutcomeRollbackRefused},
		"a rollback from later":         {update.ActionRollback, time.Hour, nil, true, update.OutcomeRollbackRefused},
		"a rollback just asked for":     {update.ActionRollback, -time.Minute, nil, false, ""},
		"an install that waits":         {update.ActionInstall, -time.Hour, nil, false, ""},
		"an update has yet to be ended": {update.ActionRollback, -time.Hour, &unsettled, true, update.OutcomeUnsettled},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			req := update.Request{
				Action: tt.action, Trigger: update.TriggerRequest, RequestedAt: time.Now().Add(tt.ago), By: "admin",
			}
			if tt.action == update.ActionRollback {
				req.Version = "0.28.0"
			}
			if err := update.SaveRequest(dir, req); err != nil {
				t.Fatal(err)
			}
			if tt.last != nil {
				if err := update.SaveStatus(dir, *tt.last); err != nil {
					t.Fatal(err)
				}
			}
			err := update.DropExpiredRollback(dir, "0.29.0")
			if errors.Is(err, update.ErrRollbackRefused) != tt.dropped || (err != nil && !tt.dropped) {
				t.Fatalf("DropExpiredRollback = %v; want dropped %v", err, tt.dropped)
			}
			if _, waits, pendErr := update.PendingRequest(dir); pendErr != nil || waits == tt.dropped {
				t.Errorf("request waits = %v (%v), want %v", waits, pendErr, !tt.dropped)
			}
			if st, _, loadErr := update.LoadStatus(dir); loadErr != nil || st.Outcome != tt.want {
				t.Errorf("last attempt = %+v (%v), want %q", st, loadErr, tt.want)
			}
		})
	}
	// One that replaced the expired one meanwhile is not the one that was judged.
	dir := t.TempDir()
	fresh := update.Request{
		Action: update.ActionRollback, Trigger: update.TriggerRequest, RequestedAt: time.Now().UTC(), By: "admin", Version: "0.28.0",
	}
	if err := update.SaveRequest(dir, fresh); err != nil {
		t.Fatal(err)
	}
	expired := fresh
	expired.RequestedAt = fresh.RequestedAt.Add(-time.Hour)
	if taken, err := update.TakeSame(dir, expired); taken || err != nil {
		t.Errorf("the fresh request was taken for the expired one: %v (%v)", taken, err)
	}
	if _, waits, err := update.PendingRequest(dir); !waits || err != nil {
		t.Errorf("the fresh request waits = %v (%v)", waits, err)
	}
	if err := update.DropExpiredRollback(t.TempDir(), "0.29.0"); err != nil {
		t.Errorf("with none waiting = %v", err)
	}
}

// A rollback discards what was saved since the update, so one that could not run
// when it was asked for must not run later, when nobody is looking.
func TestRollbackNeverWaits(t *testing.T) {
	for name, block := range map[string]func(*testing.T, *fixture){
		"a run was active": func(t *testing.T, f *fixture) {
			requestRollback(t, f.dataDir)
			stop, err := update.NewRunGuard(f.dataDir).Acquire()
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			_, err = f.updater.Run(t.Context())
			if !errors.Is(err, update.ErrRollbackRefused) {
				t.Fatalf("Run during a run = %v; want ErrRollbackRefused", err)
			}
			if st := update.StatusFor(time.Now(), "0.29.0", "", err); st.Outcome != update.OutcomeRollbackRefused {
				t.Errorf("outcome = %q", st.Outcome)
			}
		},
		"a run started and ended first": func(t *testing.T, f *fixture) {
			requestRollback(t, f.dataDir)
			_, raised, err := update.RaiseRequest(f.dataDir, "0.29.0") // as the service does then
			if raised || !errors.Is(err, update.ErrRollbackRefused) {
				t.Fatalf("RaiseRequest = %v, %v; want ErrRollbackRefused", raised, err)
			}
			st, _, err := update.LoadStatus(f.dataDir)
			if err != nil || st.Outcome != update.OutcomeRollbackRefused || st.From != "0.29.0" {
				t.Errorf("status = %+v, %v", st, err)
			}
		},
		"nothing took the request":   refusedAt(-time.Hour, "0.28.0"),
		"the request is from later":  refusedAt(time.Hour, "0.28.0"),
		"it was for another version": refusedAt(0, "0.27.0"),
	} {
		t.Run(name, func(t *testing.T) {
			f := updated(t)
			block(t, f)
			if _, found, err := update.PendingRequest(f.dataDir); err != nil || found {
				t.Fatalf("the request still waits: %v, %v", found, err)
			}
			// The next run of the verb, after the run has ended.
			if got, err := f.updater.Run(t.Context()); err == nil {
				t.Errorf("a later run went to %q", got)
			}
			if len(f.method.calls) != 0 || f.read(t, "widget.db") != "migrated" {
				t.Errorf("calls = %v, widget.db = %q; want nothing done", f.method.calls, f.read(t, "widget.db"))
			}
		})
	}
}

// The old state carries the old update choice; the operator's current one
// wins, so turning updates off and then rolling back keeps them off.
func TestRollbackKeepsTheCurrentUpdateChoice(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	if err := update.SaveSettings(f.dataDir, update.Settings{Mode: update.ModeAutomatic}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatalf("update: %v", err)
	}
	f.updater.Running = "0.29.0"
	if err := update.SaveSettings(f.dataDir, update.Settings{Mode: update.ModeOff}); err != nil {
		t.Fatal(err)
	}
	requestRollback(t, f.dataDir)
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if got, err := update.LoadSettings(f.dataDir); err != nil || got.Mode != update.ModeOff {
		t.Fatalf("settings after rollback = %+v, %v; want off", got, err)
	}
}

// A rollback whose previous release does not come up goes forward again, to
// the release and the state it started from.
func TestFailedRollbackRestoresTheRunningRelease(t *testing.T) {
	f := updated(t)
	f.healthy = func(v string) bool { return v != "0.28.0" }
	requestRollback(t, f.dataDir)

	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "the rollback to 0.28.0 failed and 0.29.0 was restored") {
		t.Fatalf("Run = %v; want a failed rollback that restored 0.29.0", err)
	}
	want := []string{"stop", "reapply v0.28.0", "start", "stop", "apply v0.29.0", "start"}
	if !slices.Equal(f.method.calls, want) {
		t.Fatalf("calls = %v; want %v", f.method.calls, want)
	}
	if got := f.read(t, "installed"); got != "v0.29.0" {
		t.Fatalf("installed = %q; want v0.29.0", got)
	}
	if got := f.read(t, "widget.db"); got != "migrated" {
		t.Fatalf("widget.db = %q; want the state the rollback started from", got)
	}
	if left := f.leftovers(t); len(left) != 0 {
		t.Fatalf("left behind %v; the used rollback point and staging should be gone", left)
	}
}

// roots#478: a failed update whose rollback also fails names the state copy
// only while it exists.
func TestRollbackFailureNamesOnlyAStateCopyThatExists(t *testing.T) {
	t.Run("state restored, previous release unhealthy", func(t *testing.T) {
		f := newFixture(t, "0.28.0", "v0.29.0")
		f.healthy = func(string) bool { return false }
		_, err := f.updater.Run(t.Context())
		if err == nil || errors.Is(err, update.ErrRolledBack) || strings.Contains(err.Error(), "kept at") ||
			!strings.Contains(err.Error(), "0.28.0 was reinstalled on its restored state") {
			t.Fatalf("Run = %v; want the state named as restored, no copy path", err)
		}
	})
	t.Run("service would not stop for the restore", func(t *testing.T) {
		f := newFixture(t, "0.28.0", "v0.29.0")
		f.healthy = func(v string) bool { return v != "0.29.0" }
		f.method.failStop = 2
		_, err := f.updater.Run(t.Context())
		if err == nil || !strings.Contains(err.Error(), "the state copy is kept at ") {
			t.Fatalf("Run = %v; want the state copy named", err)
		}
		path := err.Error()[strings.LastIndex(err.Error(), "kept at ")+len("kept at "):]
		if _, statErr := os.Stat(filepath.Join(path, "widget.db")); statErr != nil {
			t.Fatalf("the named state copy %s does not exist: %v", path, statErr)
		}
	})
}

// A rollback request calls out nowhere, so Due runs it even while updates are
// off or setup state is unreadable; an install request is still dropped.
func TestDueRunsARollbackWhateverTheGate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mode  update.Mode
		setup func() (bool, error)
	}{
		{name: "off", mode: update.ModeOff, setup: claimed},
		{name: "setup state unreadable", mode: update.ModeCheck, setup: func() (bool, error) { return false, errors.New("unreadable") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := update.SaveSettings(dir, update.Settings{Mode: tc.mode}); err != nil {
				t.Fatal(err)
			}
			requestRollback(t, dir)
			got, _, dropped, err := update.Due(dir, tc.setup)
			if err != nil || got != update.TriggerRollback || dropped {
				t.Fatalf("Due = %q, dropped %v, %v; want rollback", got, dropped, err)
			}
			if _, _, _, err = update.Due(dir, nil); err == nil {
				t.Fatal("Due without a setup predicate ran the rollback")
			}
		})
	}
}

// A writer must say who a request stands for: leaving it out must not turn an
// automatic install into an administrator's, or the other way round.
func TestRequestsNeedATrigger(t *testing.T) {
	dir := t.TempDir()
	for _, req := range []update.Request{
		{Action: update.ActionInstall},
		{Action: update.ActionRollback},
		{Action: update.ActionInstall, Trigger: update.TriggerRollback},
		{Action: update.ActionRollback, Trigger: update.TriggerAutomatic},
	} {
		if err := update.SaveRequest(dir, req); !errors.Is(err, update.ErrTrigger) {
			t.Errorf("SaveRequest(%+v) = %v; want ErrTrigger", req, err)
		}
	}
	nameless := update.Request{Action: update.ActionRollback, Trigger: update.TriggerRequest}
	if err := update.SaveRequest(dir, nameless); !errors.Is(err, update.ErrRollbackTarget) {
		t.Errorf("SaveRequest of a rollback without a version = %v; want ErrRollbackTarget", err)
	}
	// A file from before the trigger is still read: a rollback was only ever
	// an administrator's, an install may have been a scheduled one.
	for action, want := range map[update.Action]update.Trigger{
		update.ActionInstall:  update.TriggerAutomatic,
		update.ActionRollback: update.TriggerRequest,
	} {
		writeFile(t, filepath.Join(dir, update.RequestName),
			`{"action":"`+string(action)+`","requestedAt":"2026-12-22T03:00:00+02:00","by":"admin"}`)
		if req, found, err := update.TakeRequest(dir); err != nil || !found || req.Trigger != want {
			t.Errorf("old %s request = %+v, %v, %v; want trigger %q", action, req, found, err, want)
		}
	}
}

func TestRequestsNeedAnAction(t *testing.T) {
	dir := t.TempDir()
	if err := update.SaveRequest(dir, update.Request{RequestedAt: time.Now()}); !errors.Is(err, update.ErrAction) {
		t.Fatalf("SaveRequest without an action = %v; want ErrAction", err)
	}
	writeFile(t, filepath.Join(dir, update.RequestName), `{"action":"downgrade","requestedAt":"2026-12-19T00:00:00Z","by":"x"}`)
	if _, _, dropped, err := update.Due(dir, claimed); !errors.Is(err, update.ErrAction) || !dropped {
		t.Fatalf("Due with an unknown action = dropped %v, %v; want dropped with ErrAction", dropped, err)
	}
	if _, pending, err := update.PendingRequest(dir); pending || err != nil {
		t.Fatalf("the bad request is still waiting: %v, %v", pending, err)
	}
}
