// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// wentBack is a host whose older release keeps its files beside the data. That
// one updated, the newer one took its folders over, and then went back to it:
// by a rollback, or by undoing the update, which had been cut off.
func wentBack(t *testing.T, byRollback bool) (f *fixture, place string) {
	t.Helper()
	f = newFixture(t, "0.28.0", "v0.29.0")
	place = oneLevelDown(t, f)
	healthy := f.healthy
	if byRollback {
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		requestRollback(t, f.dataDir)
	} else {
		f.healthy = func(version string) bool {
			if strings.TrimPrefix(version, "v") == "0.29.0" {
				panic(powerCut{})
			}
			return true
		}
		if !cutAt(t, f.updater, func() {}) {
			t.Fatal("the update was not cut off")
		}
		f.healthy = func(version string) bool { return strings.TrimPrefix(version, "v") != "0.29.0" }
	}
	serviceOwns(t, f)
	f.updater.Running = "0.29.0"
	if _, err := f.updater.Run(t.Context()); byRollback != (err == nil) || err != nil && !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("going back: %v", err)
	}
	f.healthy, f.updater.Running = healthy, "0.28.0"
	return f, place
}

// oldAttempt puts an unfinished update beside the data, as an older release that
// was cut off after the new package went on leaves it.
func oldAttempt(t *testing.T, f *fixture, name, from, to string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(f.dataDir), ".widget-update-"+name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "attempt.json"), `{"from":"`+from+`","to":"`+to+`"}`)
	if err := chmod(filepath.Join(dir, "attempt.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTheFolderOfAReleaseThatWasGoneBackToIsTaken(t *testing.T) {
	for name, byRollback := range map[string]bool{"by a rollback": true, "by undoing an update": false} {
		t.Run(name, func(t *testing.T) {
			f, place := wentBack(t, byRollback)
			oldAttempt(t, f, "SECOND", "0.28.0", "0.29.0")
			f.updater.Running = "0.29.0"
			if !update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) {
				t.Fatal("the update that was cut off does not count as unfinished")
			}
			if err := f.updater.TakeOldFolders(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(place, ".widget-update-SECOND", "attempt.json")); err != nil {
				t.Errorf("it is not in the place: %v", err)
			}
			if err := os.RemoveAll(filepath.Join(place, ".widget-update-SECOND")); err != nil {
				t.Fatal(err)
			}

			// That was the one time, until that release is gone back to once more.
			left(t, f, oldAttempt(t, f, "THIRD", "0.28.0", "0.29.0"))
		})
	}
}

// left checks that nothing beside the data is taken, or counts as unfinished,
// and that the boot job says so.
func left(t *testing.T, f *fixture, dirs ...string) {
	t.Helper()
	if update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) {
		t.Error("it counts as an update to finish")
	}
	leftByTheRun(t, f, dirs...)
}

func leftByTheRun(t *testing.T, f *fixture, dirs ...string) {
	t.Helper()
	var log bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&log, nil))
	err := f.updater.TakeOldFolders()
	f.updater.Log = nil
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		if _, err = os.Lstat(dir); err != nil {
			t.Errorf("%s was taken: %v", dir, err)
		}
		if !strings.Contains(log.String(), dir) || !strings.Contains(log.String(), "move it to the place") {
			t.Errorf("the log does not say that %s is left and what to do: %s", dir, log.String())
		}
	}
}

func TestAnotherFolderIsLeft(t *testing.T) {
	t.Run("nobody went back", func(t *testing.T) {
		f := newFixture(t, "0.29.0", "")
		oneLevelDown(t, f)
		serviceOwns(t, f)
		// The first run finds nothing beside the data.
		if err := f.updater.TakeOldFolders(); err != nil {
			t.Fatal(err)
		}
		left(t, f, oldAttempt(t, f, "OTHER", "0.28.0", "0.29.0"))
	})
	t.Run("the release keeps its files in the place", func(t *testing.T) {
		f := newFixture(t, "0.28.0", "v0.29.0")
		oneLevelDown(t, f)
		serviceOwns(t, f)
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.updater.Running = "0.29.0"
		requestRollback(t, f.dataDir)
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		left(t, f, oldAttempt(t, f, "OTHER", "0.28.0", "0.29.0"))
	})
	t.Run("another release made it", func(t *testing.T) {
		f, _ := wentBack(t, true)
		f.updater.Running = "0.29.0"
		left(t, f, oldAttempt(t, f, "OTHER", "0.27.0", "0.29.0"))
	})
	t.Run("it is of an update to another release", func(t *testing.T) {
		f, _ := wentBack(t, true)
		f.updater.Running = "0.29.0"
		dir := oldAttempt(t, f, "OTHER", "0.28.0", "0.30.0")
		if err := f.updater.TakeOldFolders(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(dir); err != nil {
			t.Errorf("it was taken: %v", err)
		}
	})
	t.Run("there are two", func(t *testing.T) {
		f, _ := wentBack(t, true)
		f.updater.Running = "0.29.0"
		left(t, f, oldAttempt(t, f, "ONE", "0.28.0", "0.29.0"), oldAttempt(t, f, "TWO", "0.28.0", "0.29.0"))
	})
	t.Run("the running release is not known", func(t *testing.T) {
		f, _ := wentBack(t, true)
		f.updater.Running = ""
		dir := oldAttempt(t, f, "OTHER", "0.28.0", "0.29.0")
		if err := f.updater.TakeOldFolders(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(dir); err != nil {
			t.Errorf("it was taken: %v", err)
		}
	})
}

// Wherever going back to the older release is cut short, that is finished first,
// and no folder beside the data is taken in its place.
func TestAnotherFolderIsLeftWhileTheRollbackIsFinished(t *testing.T) {
	cuts, tried := 1, 0
	for ; ; cuts++ {
		f := newFixture(t, "0.28.0", "v0.29.0")
		place := oneLevelDown(t, f)
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		serviceOwns(t, f)
		f.updater.Running = "0.29.0"
		requestRollback(t, f.dataDir)
		count := 0
		if !cutAt(t, f.updater, func() {
			if count++; count == cuts {
				panic(powerCut{})
			}
		}) {
			break
		}
		f.updater.Running = afterCut(f, "0.29.0")
		inPlace := false
		for _, name := range folders(t, place) {
			for _, mark := range []string{"asked.json", "state.begun", "forward.json"} {
				if _, err := os.Lstat(filepath.Join(place, name, mark)); err == nil {
					inPlace = true
				}
			}
		}
		if !inPlace || !update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) {
			continue
		}
		dir := oldAttempt(t, f, "OTHER", "0.28.0", "0.29.0")
		tried++
		if _, err := f.updater.Run(t.Context()); err != nil && !errors.Is(err, update.ErrRolledBack) {
			t.Fatalf("cut after step %d: %v", cuts, err)
		}
		if _, err := os.Lstat(dir); err != nil {
			t.Errorf("cut after step %d: the other folder was taken: %v", cuts, err)
		}
	}
	if tried < 3 {
		t.Fatalf("only %d of %d cuts left a rollback to finish in the place", tried, cuts)
	}
}

// Undoing the update ends it. The older release runs then, and whatever lies
// beside its data starts no other round.
func TestAnUndoneUpdateIsNotUndoneAgain(t *testing.T) {
	f, _ := wentBack(t, false)
	for _, name := range []string{"ONE", "TWO", "THREE"} {
		dir := oldAttempt(t, f, name, "0.28.0", "0.29.0")
		f.method.calls = nil
		f.updater.Running, f.updater.Source = "0.28.0", fakeSource{latest: "v0.28.0"}
		leftByTheRun(t, f, dir)
		if _, err := f.updater.Run(t.Context()); err == nil || len(f.method.calls) != 0 {
			t.Errorf("%s: Run = %v, and it did %v; want nothing to do", name, err, f.method.calls)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
}

// The folder that belongs to the release may lie beside another one. Leaving
// both does not use up the one time.
func TestAFolderLeftDoesNotUseUpTheTakeover(t *testing.T) {
	f, place := wentBack(t, true)
	f.updater.Running = "0.29.0"
	genuine := oldAttempt(t, f, "GENUINE", "0.28.0", "0.29.0")
	other := oldAttempt(t, f, "OTHER", "0.28.0", "0.29.0")
	left(t, f, genuine, other)
	if err := os.RemoveAll(other); err != nil {
		t.Fatal(err)
	}
	if err := f.updater.TakeOldFolders(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(place, filepath.Base(genuine))); err != nil {
		t.Errorf("the folder was not taken once it was alone: %v", err)
	}
}
