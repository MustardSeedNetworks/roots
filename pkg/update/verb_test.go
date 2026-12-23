// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/callout"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// claimed and unclaimed are the product's first-run setup predicate.
func claimed() (bool, error)   { return true, nil }
func unclaimed() (bool, error) { return false, nil }

// Due runs before any network call, so it alone decides whether a scheduled
// run calls out. A request that is due is left for Updater.Run to take under
// the run lock; one that is not is dropped.
func TestDueDecidesFromTheDataDirectory(t *testing.T) {
	for _, tc := range []struct {
		name        string
		settings    *update.Settings // nil: no file, the default
		unclaimed   bool
		request     bool
		kept        bool // the request is a kept automatic install
		want        update.Trigger
		wantDropped bool
		wantPending bool
	}{
		{name: "default", want: update.TriggerNone},
		{name: "default, requested", request: true, want: update.TriggerRequest, wantPending: true},
		{name: "off", settings: &update.Settings{Mode: update.ModeOff}, want: update.TriggerNone},
		{name: "checking only", settings: &update.Settings{Mode: update.ModeCheck}, want: update.TriggerNone},
		{name: "automatic", settings: &update.Settings{Mode: update.ModeAutomatic}, want: update.TriggerAutomatic},
		{
			name: "requested", settings: &update.Settings{Mode: update.ModeCheck}, request: true,
			want: update.TriggerRequest, wantPending: true,
		},
		{
			name: "request left after updates were turned off", settings: &update.Settings{Mode: update.ModeOff}, request: true,
			want: update.TriggerNone, wantDropped: true,
		},
		{
			name: "automatic before setup", settings: &update.Settings{Mode: update.ModeAutomatic}, unclaimed: true,
			want: update.TriggerNone,
		},
		{
			name: "request before setup", settings: &update.Settings{Mode: update.ModeCheck}, unclaimed: true, request: true,
			want: update.TriggerNone, wantDropped: true,
		},
		{
			name: "default, request before setup", unclaimed: true, request: true,
			want: update.TriggerNone, wantDropped: true,
		},
		{
			name: "kept, still automatic", settings: &update.Settings{Mode: update.ModeAutomatic}, request: true, kept: true,
			want: update.TriggerAutomatic, wantPending: true,
		},
		{
			name: "kept, then automatic turned off", settings: &update.Settings{Mode: update.ModeCheck}, request: true, kept: true,
			want: update.TriggerNone, wantDropped: true,
		},
		{
			name: "requested in automatic mode", settings: &update.Settings{Mode: update.ModeAutomatic}, request: true,
			want: update.TriggerRequest, wantPending: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.settings != nil {
				if err := update.SaveSettings(dir, *tc.settings); err != nil {
					t.Fatal(err)
				}
			}
			if tc.request {
				from := update.TriggerRequest
				if tc.kept {
					from = update.TriggerAutomatic
				}
				if err := update.SaveRequest(dir, update.Request{Action: update.ActionInstall, Trigger: from, RequestedAt: time.Now(), By: "admin"}); err != nil {
					t.Fatal(err)
				}
			}
			setup := claimed
			if tc.unclaimed {
				setup = unclaimed
			}
			got, _, dropped, err := update.Due(dir, setup)
			if err != nil || got != tc.want || dropped != tc.wantDropped {
				t.Fatalf("Due = %q, dropped %v, %v; want %q, dropped %v", got, dropped, err, tc.want, tc.wantDropped)
			}
			if _, pending, err := update.PendingRequest(dir); err != nil || pending != tc.wantPending {
				t.Fatalf("PendingRequest after Due = %v, %v; want %v", pending, err, tc.wantPending)
			}
		})
	}
}

// A setup state the product cannot read fails closed and drops the request.
func TestDueDropsTheRequestWhenSetupStateIsUnreadable(t *testing.T) {
	dir := t.TempDir()
	if err := update.SaveSettings(dir, update.Settings{Mode: update.ModeCheck}); err != nil {
		t.Fatal(err)
	}
	if err := update.SaveRequest(dir, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "admin"}); err != nil {
		t.Fatal(err)
	}
	unreadable := func() (bool, error) { return false, errors.New("credential store unreadable") }
	got, _, dropped, err := update.Due(dir, unreadable)
	if err == nil || got != update.TriggerNone || !dropped {
		t.Fatalf("Due with an unreadable setup state = %q, dropped %v, %v; want an error, nothing due, dropped", got, dropped, err)
	}
	if _, pending, err := update.PendingRequest(dir); err != nil || pending {
		t.Fatalf("PendingRequest = %v, %v; want the request taken", pending, err)
	}
}

// A verb that passes no setup predicate fails loudly and installs nothing.
func TestDueRequiresTheSetupPredicate(t *testing.T) {
	dir := t.TempDir()
	if err := update.SaveSettings(dir, update.Settings{Mode: update.ModeAutomatic}); err != nil {
		t.Fatal(err)
	}
	got, _, _, err := update.Due(dir, nil)
	if !errors.Is(err, callout.ErrNoPredicate) || got != update.TriggerNone {
		t.Fatalf("Due without a setup predicate = %q, %v; want nothing due and ErrNoPredicate", got, err)
	}
}

// The request file is written by the service account and taken by root, so
// it gets the same strict read as the settings.
func TestTakeRequestRefusesWhatItCannotTrust(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, update.RequestName),
		[]byte(`{"requestedAt":"2026-12-14T00:00:00Z","by":"a","version":"0.0.1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := update.TakeRequest(dir); err == nil {
		t.Fatal("TakeRequest accepted a request naming a version")
	}
}

// The daemon shows who asked while the request waits, so reading it must not
// take it.
func TestPendingRequestReadsWithoutTaking(t *testing.T) {
	dir := t.TempDir()
	if err := update.SaveRequest(dir, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "admin"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		req, pending, err := update.PendingRequest(dir)
		if err != nil || !pending || req.By != "admin" {
			t.Fatalf("PendingRequest = %+v, %v, %v; want admin's request, still waiting", req, pending, err)
		}
	}
}

func TestStatusRecordsTheOutcome(t *testing.T) {
	at := time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		err  error
		want update.Outcome
	}{
		{nil, update.OutcomeInstalled},
		{fmt.Errorf("%w: latest is v0.28.0", update.ErrNotNewer), update.OutcomeUpToDate},
		{update.ErrRunActive, update.OutcomeRunActive},
		{update.ErrRollbackRefused, update.OutcomeRollbackRefused},
		{fmt.Errorf("%w: health check", update.ErrRolledBack), update.OutcomeRolledBack},
		{errors.New("verify: signature"), update.OutcomeFailed},
	} {
		dir := t.TempDir()
		installed := ""
		if tc.err == nil {
			installed = "0.29.0"
		}
		if err := update.SaveStatus(dir, update.StatusFor(at, "0.28.0", installed, tc.err)); err != nil {
			t.Fatal(err)
		}
		got, ok, err := update.LoadStatus(dir)
		if err != nil || !ok || got.Outcome != tc.want || got.From != "0.28.0" || !got.At.Equal(at) {
			t.Fatalf("status for %v = %+v, %v, %v; want %q", tc.err, got, ok, err, tc.want)
		}
		if (tc.err != nil) != (got.Error != "") {
			t.Fatalf("status error = %q for %v", got.Error, tc.err)
		}
	}
	if _, ok, err := update.LoadStatus(t.TempDir()); ok || err != nil {
		t.Fatalf("LoadStatus with no attempt = %v, %v; want none", ok, err)
	}
}

// A temp file left in the data directory, here a hard link to a file outside
// it, is replaced rather than written through.
func TestSaveNeverWritesThroughALeftoverTempFile(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(dir, update.SettingsName+".tmp")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	if err := update.SaveSettings(dir, update.Settings{Mode: update.ModeCheck}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "keep" {
		t.Fatalf("the linked file = %q, %v; want it untouched", got, err)
	}
}

// A settings file the verb cannot read still consumes the request, so a
// trigger watching for the request cannot loop.
func TestDueTakesTheRequestEvenWhenSettingsAreBad(t *testing.T) {
	dir := t.TempDir()
	if err := update.SaveRequest(dir, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "admin"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, update.SettingsName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _, dropped, err := update.Due(dir, claimed)
	if err == nil || got != update.TriggerNone || !dropped {
		t.Fatalf("Due with bad settings = %q, dropped %v, %v; want an error, nothing due, request dropped", got, dropped, err)
	}
	if _, pending, err := update.PendingRequest(dir); err != nil || pending {
		t.Fatalf("PendingRequest = %v, %v; want the request taken", pending, err)
	}
}
