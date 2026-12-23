// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// Only the question before a removal refuses on a mark that cannot be read. An
// update and a rollback do beside one what they do without it, and leave it.
func TestADamagedMarkHoldsBackNoUpdateAndNoRollback(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	damaged := filepath.Join(filepath.Dir(f.dataDir), ".widget-update-DAMAGED")
	if err := update.MakePrivateDir(damaged, f.updater.DataDirTrust); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(damaged, "attempt.json"), `{"from":"0.28`)
	if update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) {
		t.Error("it counts as an update to finish")
	}

	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("the update = %q, %v; want 0.29.0", got, err)
	}
	f.updater.Running, f.method.calls = "0.29.0", nil
	requestRollback(t, f.dataDir)
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
		t.Fatalf("the rollback = %q, %v; want 0.28.0", got, err)
	}
	if want := []string{"stop", "reapply v0.28.0", "start"}; !slices.Equal(f.method.calls, want) {
		t.Errorf("calls = %v; want %v", f.method.calls, want)
	}
	if got := f.read(t, "widget.db"); got != "results" {
		t.Errorf("widget.db after the rollback = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(damaged, "attempt.json")); err != nil {
		t.Errorf("the damaged mark is gone: %v", err)
	}
	if err := question(t, f); !errors.Is(err, update.ErrCannotTell) {
		t.Errorf("--unfinished = %v; want ErrCannotTell", err)
	}
}

// A rollback refuses a point it cannot read before it touches anything, begun or
// not.
func TestADamagedPointStopsTheRollbackAlone(t *testing.T) {
	f := updated(t)
	point := filepath.Join(rollbackDir(f), "point.json")
	if _, err := os.Lstat(point); err != nil {
		t.Fatal(err)
	}
	writeFile(t, point, `{"version":`)
	requestRollback(t, f.dataDir)
	if got, err := f.updater.Run(t.Context()); err == nil || got != "" || len(f.method.calls) != 0 {
		t.Errorf("the rollback = %q, %v, calls %v; want an error before anything is touched", got, err, f.method.calls)
	}
	if err := question(t, f); err != nil {
		t.Errorf("--unfinished = %v; want nil, as no rollback had begun", err)
	}
}

// Root's own folder that others may use now is still root's, so what it says is not
// passed over. On Windows anybody may have made such a folder, and it must not hold
// a removal back.
func TestAFolderOthersMayUse(t *testing.T) {
	for name, mark := range map[string]string{"whole": `{"from":"0.28.0","to":"0.29.0"}`, "damaged": `{"from":`} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "")
			dir := filepath.Join(filepath.Dir(f.dataDir), ".widget-update-OPEN")
			if err := update.MakePrivateDir(dir, f.updater.DataDirTrust); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "attempt.json"), mark)
			letAnyoneWrite(t, dir)
			var want error
			if runtime.GOOS != "windows" {
				want = update.ErrCannotTell
			}
			if err := question(t, f); !errors.Is(err, want) {
				t.Errorf("--unfinished = %v; want %v", err, want)
			}
		})
	}
}

func question(t *testing.T, f *fixture) error {
	t.Helper()
	return update.CLI{Product: f.updater.Product, DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust}.
		RunPrivileged(t.Context(), update.Args{Unfinished: true})
}
