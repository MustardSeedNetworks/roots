// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// While the previous release goes back the service is down, so the status on disk
// and the updater's log are all there is to say so.
func TestAnUndoingSaysThatItGoesOn(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	var log bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&log, nil))
	health, goingBack := f.updater.Health, map[string]string{}
	f.updater.Health = func(ctx context.Context, version string) error {
		st, found, err := update.LoadStatus(f.dataDir)
		if err != nil || !found {
			t.Errorf("LoadStatus = %v, %v", found, err)
		}
		goingBack[version], _ = st.PuttingBack()
		if version == "0.29.0" {
			return errors.New("no answer")
		}
		return health(ctx, version)
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the update undone", err)
	}
	if goingBack["0.29.0"] != "" || goingBack["0.28.0"] != "0.28.0" {
		t.Errorf("going back = %v, want 0.28.0 only once the update has failed", goingBack)
	}
	for _, want := range []string{"can take several minutes", "event=update.failed cause=failed", "event=update.rolled_back cause=failed took="} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, log.String())
		}
	}
}

func TestPuttingBack(t *testing.T) {
	for name, tc := range map[string]struct {
		status update.Status
		want   string
	}{
		"an update":           {update.Status{Outcome: update.OutcomeUnsettled, From: "1.9.0", To: "1.10.0"}, ""},
		"back from a later":   {update.Status{Outcome: update.OutcomeUnsettled, From: "1.10.0", To: "1.9.0"}, "1.9.0"},
		"back, already there": {update.Status{Outcome: update.OutcomeUnsettled, From: "1.9.0", To: "1.9.0"}, "1.9.0"},
		"done":                {update.Status{Outcome: update.OutcomeRolledBack, From: "1.10.0", To: "1.9.0"}, ""},
		"with a v":            {update.Status{Outcome: update.OutcomeUnsettled, From: "v1.9.0", To: "1.9.0"}, "1.9.0"},
		"not a version":       {update.Status{Outcome: update.OutcomeUnsettled, From: "dev", To: "1.9.0"}, ""},
		"no target":           {update.Status{Outcome: update.OutcomeUnsettled, From: "1.9.0"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got, ok := tc.status.PuttingBack(); got != tc.want || ok != (tc.want != "") {
				t.Errorf("PuttingBack = %q, %v, want %q", got, ok, tc.want)
			}
		})
	}
}
