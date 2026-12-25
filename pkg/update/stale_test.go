// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// nextRun is a scheduled run that finds nothing to install, by the release running.
func nextRun(t *testing.T, f *fixture, running string) string {
	t.Helper()
	f.updater.Running, f.method.calls = running, nil
	var logged bytes.Buffer
	c := update.CLI{
		Product: f.updater.Product, Running: running, DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
		SetupComplete: func() (bool, error) { return true, nil },
		Log:           slog.New(slog.NewTextHandler(&logged, nil)), Out: &bytes.Buffer{},
	}
	update.SetUpdater(&c, f.updater)
	if err := c.Run(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Fatalf("the scheduled run: %v", err)
	}
	return logged.String()
}

// published reports whether the offer's file is there, whatever it says.
func published(f *fixture) bool {
	_, err := os.Lstat(filepath.Join(f.dataDir, update.RollbackName))
	return err == nil
}

func kept(f *fixture) []string {
	var names []string
	entries, _ := os.ReadDir(rollbackDir(f))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestARollbackIsOfferedOnlyToItsOwnRelease(t *testing.T) {
	f := updated(t)
	for running, want := range map[string]bool{
		"0.29.0": true, "v0.29.0": true, "0.30.0": false, "0.28.0": false, "": false,
	} {
		if point, found, err := update.LoadRollbackPoint(f.dataDir, running); found != want || err != nil {
			t.Errorf("with %q running: offered = %v (%+v, %v), want %v", running, found, point, err, want)
		}
	}
}

func TestARunRemovesARollbackThatCannotWork(t *testing.T) {
	remove := func(names ...string) func(*testing.T, *fixture) {
		return func(t *testing.T, f *fixture) {
			if err := os.RemoveAll(filepath.Join(append([]string{rollbackDir(f)}, names...)...)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, tc := range map[string]struct {
		running string
		prepare func(*testing.T, *fixture)
		stays   bool
	}{
		"nothing has changed":                {"0.29.0", nil, true},
		"the release is not known":           {"dev", nil, true},
		"a newer one was installed":          {"0.30.0", nil, false},
		"the previous release's package":     {"0.29.0", remove("previous", "widget_0.28.0_amd64.deb"), false},
		"the running release's package":      {"0.29.0", remove("next", "widget_0.29.0_amd64.deb"), false},
		"the copy of the data":               {"0.29.0", remove("state"), false},
		"the removal was cut off before":     {"0.30.0", remove("previous"), false},
		"the rest is there, the offer isn't": {"0.30.0", func(t *testing.T, f *fixture) { _ = os.Remove(filepath.Join(f.dataDir, update.RollbackName)) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := updated(t)
			writeFile(t, filepath.Join(rollbackDir(f), "hold.json"), `{"version":"0.27.0"}`)
			if tc.prepare != nil {
				tc.prepare(t, f)
			}
			before := kept(f)
			logged := nextRun(t, f, tc.running)
			if published(f) != tc.stays {
				t.Errorf("the offer is there = %v, want %v\n%s", published(f), tc.stays, logged)
			}
			after := kept(f)
			if tc.stays && !slices.Equal(after, before) {
				t.Errorf("the folder holds %q, want %q", after, before)
			}
			for _, gone := range []string{"previous", "next", "state", "point.json"} {
				if !tc.stays && slices.Contains(after, gone) {
					t.Errorf("%s is still there: %q\n%s", gone, after, logged)
				}
			}
			if !slices.Contains(after, "hold.json") {
				t.Errorf("which release to skip is forgotten: %q", after)
			}
			if tc.stays == strings.Contains(logged, "event=update.rollback_point_removed") {
				t.Errorf("logged:\n%s", logged)
			}
			if len(f.method.calls) != 0 {
				t.Errorf("calls = %v, want none", f.method.calls)
			}
		})
	}
}

// Its database may be too new for the older release that an administrator installed by
// hand. The copy is what it can be repaired from, so it stays until there is a newer one.
func TestTheOlderReleaseKeepsTheCopyOfItsData(t *testing.T) {
	f := updated(t)
	before := kept(f)
	for range 2 {
		logged := nextRun(t, f, "0.28.0")
		if published(f) {
			t.Error("going back is still offered")
		}
		if after := kept(f); !slices.Equal(after, before) {
			t.Errorf("the folder holds %q, want %q", after, before)
		}
		copied := filepath.Join(rollbackDir(f), "state")
		if !strings.Contains(logged, "event=update.state_copy_kept") || !strings.Contains(logged, filepath.Base(rollbackDir(f))) {
			t.Errorf("the log does not say where the copy is:\n%s", logged)
		}
		if body, err := os.ReadFile(filepath.Join(copied, "widget.db")); err != nil || string(body) != "results" {
			t.Errorf("the copy holds %q, %v", body, err)
		}
	}

	f.updater.Source = fakeSource{latest: "v0.29.0"}
	f.method.calls = nil
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("the next update = %q, %v", got, err)
	}
	if point, found, err := update.LoadRollbackPoint(f.dataDir, "0.29.0"); err != nil || !found || point.Version != "0.28.0" {
		t.Errorf("after the next update the offer is %+v, %v, %v", point, found, err)
	}
}

// The offer of a point that is gone altogether goes as well.
func TestARunWithdrawsAnOfferWithoutAPoint(t *testing.T) {
	f := updated(t)
	if err := os.RemoveAll(rollbackDir(f)); err != nil {
		t.Fatal(err)
	}
	nextRun(t, f, "0.29.0")
	if published(f) {
		t.Error("going back is still offered")
	}
}

// Asked for before any run could remove it, a rollback that cannot work changes nothing.
func TestAskingForAStaleRollbackChangesNothing(t *testing.T) {
	f := updated(t)
	if err := os.RemoveAll(filepath.Join(rollbackDir(f), "previous", "widget_0.28.0_amd64.deb")); err != nil {
		t.Fatal(err)
	}
	requestRollback(t, f.dataDir)
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrNoRollbackPoint) {
		t.Errorf("Run = %v, want ErrNoRollbackPoint", err)
	}
	if len(f.method.calls) != 0 || published(f) {
		t.Errorf("calls %v, still offered: %v", f.method.calls, published(f))
	}
}
