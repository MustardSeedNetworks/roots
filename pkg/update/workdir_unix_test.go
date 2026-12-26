// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// oneLevelDown moves the fixture's data one directory down, into one that others
// may be given.
func oneLevelDown(t *testing.T, f *fixture) (place string) {
	t.Helper()
	place = filepath.Dir(f.dataDir)
	home := filepath.Join(place, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(home, "widget")
	if err := os.Rename(f.dataDir, moved); err != nil {
		t.Fatal(err)
	}
	f.dataDir, f.updater.DataDir, f.method.dataDir = moved, moved, moved
	return place
}

// serviceOwns lets others write the directory the data is in.
func serviceOwns(t *testing.T, f *fixture) {
	t.Helper()
	letAnyoneWrite(t, filepath.Dir(f.dataDir))
}

func setMode(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
}

func folders(t *testing.T, dir string) (found []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ".widget-") && entry.Name() != ".widget-updating" {
			found = append(found, entry.Name())
		}
	}
	return found
}

// The copies of the state are where only root can change them, during an update
// and after it.
func TestUpdateKeepsItsFilesOutOfTheServicesReach(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	place := oneLevelDown(t, f)
	serviceOwns(t, f)
	f.healthy = func(string) bool {
		if left := folders(t, filepath.Dir(f.dataDir)); left != nil {
			t.Errorf("%v is beside the data directory during the update", left)
		}
		return true
	}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := folders(t, place); len(got) != 1 || got[0] != ".widget-rollback" {
		t.Errorf("the place holds %v, want the rollback point", got)
	}
	f.updater.Running = "0.29.0"
	requestRollback(t, f.dataDir)
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
		t.Errorf("rollback = %q, %v", got, err)
	}
}

// Without a safe place nothing is stopped or changed.
func TestUpdateWithoutASafePlace(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can always write the system's directory")
	}
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.updater.DataDir = "/usr/widget/data"
	if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "find a place") {
		t.Errorf("Run = %v, want a refusal", err)
	}
	if len(f.method.calls) != 0 {
		t.Errorf("it touched the service: %v", f.method.calls)
	}
}

// A release can be updated and gone back to again and again: the next rollback point
// goes where the last rollback left a folder of that name.
func TestASecondUpdateCanBeRolledBack(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	place := oneLevelDown(t, f)
	serviceOwns(t, f)
	for _, round := range []string{"first", "second", "third"} {
		f.updater.Running = "0.28.0"
		writeFile(t, filepath.Join(f.dataDir, "round"), round)
		if err := update.SaveRequest(f.dataDir, update.Request{
			Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatalf("%s update: %v", round, err)
		}
		f.updater.Running = "0.29.0"
		writeFile(t, filepath.Join(f.dataDir, "round"), "changed since")
		requestRollback(t, f.dataDir)
		if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
			t.Fatalf("%s rollback = %q, %v; want 0.28.0", round, got, err)
		}
		if data, err := os.ReadFile(filepath.Join(f.dataDir, "round")); err != nil || string(data) != round {
			t.Errorf("%s rollback left the data %q, %v", round, data, err)
		}
		if _, err := os.Lstat(filepath.Join(place, ".widget-rollback", "hold.json")); err != nil {
			t.Errorf("the release that was gone back from is not held: %v", err)
		}
	}
}

// The offer is withdrawn when there is no point, not when a read failed.
func TestAStateCopyThatCannotBeReadIsStillAPoint(t *testing.T) {
	dir := t.TempDir()
	if err := update.CheckKeptState(dir); !errors.Is(err, update.ErrNoRollbackPoint) {
		t.Errorf("without a copy: %v", err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	setMode(t, dir, 0o600)
	defer setMode(t, dir, 0o700)
	if err := update.CheckKeptState(dir); err == nil || errors.Is(err, update.ErrNoRollbackPoint) {
		t.Errorf("a copy that cannot be read: %v", err)
	}
}

// Wherever a readable mark counts as unfinished, the same mark damaged is one it
// cannot tell about. A link is followed for neither.
func TestADamagedMarkIsNotPassedOver(t *testing.T) {
	for name, mark := range map[string]struct{ file, content string }{
		".widget-update-SECOND": {"attempt.json", `{"from":"0.28.0","to":"0.29.0"}`},
		".widget-rollback":      {"point.json", `{"version":"0.28.0","replacedBy":"0.29.0","at":"2026-12-23T00:00:00Z"}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.29.0", "v0.29.0")
			place := oneLevelDown(t, f)
			serviceOwns(t, f)
			dir := filepath.Join(place, name)
			if err := update.MakePrivateDir(dir, f.updater.DataDirTrust); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "asked.json"), "{}") // a rollback had begun
			writeFile(t, filepath.Join(dir, mark.file), mark.content)
			if err := question(t, f); !errors.Is(err, update.ErrUnfinished) || !strings.Contains(err.Error(), dir) {
				t.Errorf("with a readable mark: %v; want ErrUnfinished with %s", err, dir)
			}
			writeFile(t, filepath.Join(dir, mark.file), mark.content[:10])
			if err := question(t, f); !errors.Is(err, update.ErrCannotTell) || !strings.Contains(err.Error(), dir) {
				t.Errorf("with a damaged mark: %v; want ErrCannotTell with %s", err, dir)
			}
			moved := filepath.Join(t.TempDir(), "elsewhere")
			if err := errors.Join(os.Rename(dir, moved), os.Symlink(moved, dir)); err != nil {
				t.Fatal(err)
			}
			if err := question(t, f); err != nil {
				t.Errorf("through a link: %v", err)
			}
		})
	}
}
