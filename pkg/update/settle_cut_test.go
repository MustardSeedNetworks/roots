// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// busyUntilDown is a service that writes to its lock until it is down. The cut is not inside
// the stop.
type busyUntilDown struct {
	steppedMethod

	lock string
}

func (m busyUntilDown) Stop(ctx context.Context) error {
	if err := os.WriteFile(m.lock, []byte("{}"), 0o600); err != nil {
		return err
	}
	return m.fakeMethod.Stop(ctx)
}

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
		begin              func(*testing.T) *fixture
		before             string
		down, forget, busy bool
	}{
		"undoing":                             {begin: undo, before: "0.28.0"},
		"undoing, stopped before":             {begin: undo, before: "0.28.0", down: true},
		"rollback":                            {begin: back, before: "0.29.0"},
		"rollback that lost its first record": {begin: back, before: "0.29.0", forget: true},
		"undoing, busy until it is down":      {begin: undo, before: "0.28.0", busy: true},
		"rollback, busy until it is down":     {begin: back, before: "0.29.0", busy: true},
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
				if tt.busy {
					f.updater.Method = busyUntilDown{steppedMethod{f.method, step}, filepath.Join(f.updater.LockDir, instance.LockFileName)}
				}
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

// cutOnceCopied is a log at which the updater is ended once the data are copied.
type cutOnceCopied struct{}

func (cutOnceCopied) Write(line []byte) (int, error) {
	if bytes.Contains(line, []byte("event=update.state_copied")) {
		panic(powerCut{})
	}
	return len(line), nil
}

// While the data are copied the update has only its first mark. Without the note, which a full
// disk refuses, that has to do.
func TestARepeatedRunStartsWhatAnUpdateStoppedWithoutANote(t *testing.T) {
	f := beforeUpdate(t)
	askForInstall(t, f, update.TriggerRequest)
	c := update.CLI{
		Product: f.updater.Product, Running: "0.28.0", DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
		LockDir: f.updater.LockDir, Log: slog.New(slog.DiscardHandler), Out: io.Discard,
	}
	update.SetUpdater(&c, f.updater)
	if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil { // the first since the boot
		t.Fatal(err)
	}
	f.updater.Method = busyUntilDown{steppedMethod{f.method, func() {}}, filepath.Join(f.updater.LockDir, instance.LockFileName)}
	f.updater.Log = slog.New(slog.NewTextHandler(cutOnceCopied{}, nil))
	if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) || f.unfinished() {
		t.Fatal("the update was not ended while it copied the data")
	}
	f.updater.Log, f.updater.Method, f.method.down = nil, f.method, true
	if err := os.Remove(filepath.Join(filepath.Dir(f.dataDir), ".widget-updating", "stopped.json")); err != nil {
		t.Fatal(err)
	}
	if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil || !slices.Equal(f.method.calls, []string{"stop", "start"}) {
		t.Errorf("Run = %v, calls = %v", err, f.method.calls)
	}
}

// The new release runs, but the update could not be closed. A repeated run closes it: the
// new release stays and runs, and the run after that has nothing to do.
func TestARepeatedRunClosesAnUpdateThatCouldNotBeClosed(t *testing.T) {
	f := beforeUpdate(t)
	askForInstall(t, f, update.TriggerRequest)
	c := update.CLI{
		Product: f.updater.Product, Running: "0.28.0", DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
		LockDir: f.updater.LockDir, Log: slog.New(slog.DiscardHandler), Out: io.Discard,
		DaemonHealth: f.updater.Health,
	}
	update.SetUpdater(&c, f.updater)
	if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil { // the first since the boot
		t.Fatal(err)
	}
	var folder string
	f.healthy = func(version string) bool {
		if version == "0.29.0" && folder == "" {
			folder = f.attemptDir(t)
			if err := os.MkdirAll(filepath.Join(folder, "keeping.json", "in the way"), 0o700); err != nil {
				t.Error(err)
			}
		}
		return true
	}
	if _, err := f.updater.Run(t.Context()); err == nil || !f.unfinished() {
		t.Fatalf("Run = %v, unfinished = %v; want an update that could not be closed", err, f.unfinished())
	}
	if err := os.RemoveAll(filepath.Join(folder, "keeping.json")); err != nil {
		t.Fatal(err)
	}
	f.method.calls = nil
	c.Running, f.updater.Running = "0.29.0", "0.29.0"
	for _, name := range []string{"first", "second"} {
		if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil || f.unfinished() {
			t.Errorf("the %s run = %v, unfinished = %v", name, err, f.unfinished())
		}
	}
	// The package goes on again, as after every cut.
	if want := []string{"stop", "apply v0.29.0", "start"}; !slices.Equal(f.method.calls, want) {
		t.Errorf("calls = %v, want %v", f.method.calls, want)
	}
	if left := updateFolders(t, f); len(left) != 0 {
		t.Errorf("left %q", left)
	}
}
