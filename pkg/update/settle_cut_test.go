// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// The updater alone is ended, at each of its steps, and the host keeps running: the next
// repeated run has the service as it was, without a person and without a restart. A rollback
// that somebody asked for starts the service in any case. The last one has lost the record
// of what it was asked.
func TestARepeatedRunEndsWhatAnEndedUpdaterLeft(t *testing.T) {
	undo := func(t *testing.T) *fixture {
		f := beforeUpdate(t)
		askForInstall(t, f, update.TriggerRequest)
		f.healthy = func(version string) bool { return version != "0.29.0" }
		return f
	}
	back := func(t *testing.T) *fixture {
		f := updated(t)
		requestRollback(t, f.dataDir)
		return f
	}
	for name, tt := range map[string]struct {
		begin        func(*testing.T) *fixture
		before       string
		down, forget bool
	}{
		"undoing":                             {begin: undo, before: "0.28.0"},
		"undoing, stopped before":             {begin: undo, before: "0.28.0", down: true},
		"rollback":                            {begin: back, before: "0.29.0"},
		"rollback that lost its first record": {begin: back, before: "0.29.0", forget: true},
	} {
		t.Run(name, func(t *testing.T) {
			stopped := 0
			for at := 1; ; at++ {
				f := tt.begin(t)
				c := update.CLI{
					Product: f.updater.Product, Running: tt.before, DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
					LockDir: f.updater.LockDir, Log: slog.New(slog.DiscardHandler), Out: io.Discard,
				}
				update.SetUpdater(&c, f.updater)
				if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil { // the first since the boot
					t.Fatal(err)
				}
				f.method.down = tt.down
				count := 0
				step := func() {
					if count++; count == at {
						panic(powerCut{})
					}
				}
				f.updater.Method = steppedMethod{f.method, step}
				if !cutAt(t, f.updater, step) {
					break
				}
				f.updater.Method = f.method
				up := func() bool {
					if n := len(f.method.calls); n > 0 {
						return f.method.calls[n-1] != "stop"
					}
					return !tt.down
				}
				if !up() {
					stopped++
				}
				f.method.down = !up()
				if tt.forget {
					if err := os.RemoveAll(filepath.Join(rollbackDir(f), "asked.json")); err != nil {
						t.Fatal(err)
					}
				}
				c.Running = afterCut(f, tt.before)
				f.updater.Running = c.Running
				err := c.RunPrivileged(t.Context(), update.Args{Settle: true})
				if up() == tt.down || f.unfinished() {
					t.Errorf("step %d: Run = %v, the service runs: %v, unfinished: %v, %v", at, err, up(), f.unfinished(), f.method.calls)
				}
				if err = update.CheckState(f.updater.Product, f.dataDir); err != nil {
					t.Errorf("step %d: the service may not start: %v", at, err)
				}
			}
			if stopped == 0 {
				t.Error("no cut left the service stopped, so this shows nothing")
			}
		})
	}
}

// Whether the data are of the installed release cannot be told once these two are damaged.
// The note that the updater had stopped the service must not start it then.
func TestARepeatedRunStartsNothingOnDataThatAreInDoubt(t *testing.T) {
	doubted := 0
	for at := 1; ; at++ {
		f := updated(t)
		requestRollback(t, f.dataDir)
		count := 0
		step := func() {
			if count++; count == at {
				panic(powerCut{})
			}
		}
		f.updater.Method = steppedMethod{f.method, step}
		if !cutAt(t, f.updater, step) {
			break
		}
		f.updater.Method = f.method
		calls := f.method.calls
		live := filepath.Join(f.dataDir, update.LiveName)
		if _, err := os.Lstat(live); err != nil || len(calls) == 0 || calls[len(calls)-1] == "start" {
			continue
		}
		doubted++
		writeFile(t, live, "{")
		writeFile(t, filepath.Join(rollbackDir(f), "point.json"), "{")
		f.updater.Running, f.method.down = afterCut(f, "0.29.0"), true
		f.healthy = func(string) bool { return false } // it is stopped
		c := update.CLI{
			Product: f.updater.Product, Running: f.updater.Running, DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
			LockDir: f.updater.LockDir, Log: slog.New(slog.DiscardHandler), Out: io.Discard,
			DaemonHealth: func(context.Context, string) error { return errors.New("the service is stopped") },
		}
		update.SetUpdater(&c, f.updater)
		for range 2 {
			err := c.RunPrivileged(t.Context(), update.Args{Settle: true})
			if len(f.method.calls) != len(calls) || update.CheckState(f.updater.Product, f.dataDir) == nil {
				t.Errorf("step %d: Run = %v, and the service may start: %v", at, err, f.method.calls)
			}
		}
	}
	if doubted == 0 {
		t.Error("no cut left the data in doubt, so this shows nothing")
	}
}
