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
	"time"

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

// The older release can be updated and gone back to again and again. Its next
// update leaves its rollback point beside the data, where the last rollback left
// a folder of that name in the place.
func TestASecondUpdateCanBeRolledBack(t *testing.T) {
	f, place := wentBack(t, true)
	for _, round := range []string{"second", "third"} {
		setMode(t, filepath.Dir(f.dataDir), 0o700) // the older release keeps its files there
		writeFile(t, filepath.Join(f.dataDir, "round"), round)
		if err := update.SaveRequest(f.dataDir, update.Request{
			Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatalf("%s update: %v", round, err)
		}
		serviceOwns(t, f)
		f.updater.Running = "0.29.0"
		writeFile(t, filepath.Join(f.dataDir, "round"), "changed since")

		requestRollback(t, f.dataDir)
		if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
			t.Fatalf("%s rollback = %q, %v; want 0.28.0", round, got, err)
		}
		if data, err := os.ReadFile(filepath.Join(f.dataDir, "round")); err != nil || string(data) != round {
			t.Errorf("%s rollback left the data %q, %v", round, data, err)
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(f.dataDir), ".widget-rollback")); err == nil {
			t.Error("a folder is left beside the data")
		}
		if _, err := os.Lstat(filepath.Join(place, ".widget-rollback", "hold.json")); err != nil {
			t.Errorf("the release that was gone back from is not held: %v", err)
		}
		f.updater.Running = "0.28.0"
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

// Only what a rollback leaves gives way to another folder.
func TestAFolderThatIsNotUsedUpStays(t *testing.T) {
	for name, tc := range map[string]struct{ add, remove string }{
		"a point beside the hold": {add: "point.json"},
		"no hold":                 {add: "kept.json", remove: "hold.json"},
	} {
		t.Run(name, func(t *testing.T) {
			f, place := secondPoint(t)
			there := filepath.Join(place, ".widget-rollback")
			writeFile(t, filepath.Join(there, tc.add), "{}")
			if tc.remove != "" {
				if err := os.Remove(filepath.Join(there, tc.remove)); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.updater.TakeOldFolders(); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(filepath.Join(there, tc.add)); err != nil || string(data) != "{}" {
				t.Errorf("the folder in the place was replaced: %q, %v", data, err)
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(f.dataDir), ".widget-rollback", "point.json")); err != nil {
				t.Errorf("the one beside the data is gone: %v", err)
			}
		})
	}
}

// The place may have a folder that says only which update was undone.
func TestAFolderWithOnlyAnUndoneUpdateGivesWay(t *testing.T) {
	for _, name := range []string{"undone.json", "begun.json"} {
		t.Run(name, func(t *testing.T) {
			f, place := secondPoint(t)
			there := filepath.Join(place, ".widget-rollback")
			if err := os.Rename(filepath.Join(there, "hold.json"), filepath.Join(there, name)); err != nil {
				t.Fatal(err)
			}
			if err := f.updater.TakeOldFolders(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(there, "point.json")); err != nil {
				t.Errorf("the rollback point beside the data was not taken: %v", err)
			}
		})
	}
}

// A cut while the second point goes to the place leaves it for the next run, and
// at every moment the place has one of the two.
func TestTakingASecondPointIsCutShort(t *testing.T) {
	f, place := secondPoint(t)
	for cut := 1; ; cut++ {
		count := 0
		if !takeCutAt(t, f.updater, func() {
			held, err := filepath.Glob(filepath.Join(place, ".widget-*", "hold.json"))
			taken, takenErr := filepath.Glob(filepath.Join(place, ".widget-*", "point.json"))
			if err != nil || takenErr != nil || len(held)+len(taken) == 0 {
				t.Errorf("cut %d: the place has neither folder: %v, %v", cut, err, takenErr)
			}
			if count++; count == cut {
				panic(powerCut{})
			}
		}) {
			break
		}
	}
	if left, err := filepath.Glob(filepath.Join(place, ".widget-*-old")); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
	if _, err := os.Lstat(filepath.Join(place, ".widget-rollback", "point.json")); err != nil {
		t.Errorf("the point did not arrive: %v", err)
	}
}

// secondPoint is wentBack with another update by the older release, whose
// rollback point is beside the data.
func secondPoint(t *testing.T) (f *fixture, place string) {
	t.Helper()
	f, place = wentBack(t, true)
	setMode(t, filepath.Dir(f.dataDir), 0o700)
	if err := update.SaveRequest(f.dataDir, update.Request{
		Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	serviceOwns(t, f)
	f.updater.Running = "0.29.0"
	return f, place
}

func takeCutAt(t *testing.T, u *update.Updater, step func()) (cut bool) {
	t.Helper()
	update.SetAfterStep(u, step)
	defer func() {
		update.SetAfterStep(u, nil)
		if r := recover(); r != nil {
			if _, cut = r.(powerCut); !cut {
				panic(r)
			}
		}
	}()
	if err := u.TakeOldFolders(); err != nil {
		t.Fatal(err)
	}
	return false
}

// The question before a removal does not miss what it cannot read beside the data.
func TestDamageBesideTheDataIsNotPassedOver(t *testing.T) {
	t.Run("the attempt", func(t *testing.T) {
		f, _ := wentBack(t, true)
		dir := oldAttempt(t, f, "SECOND", "0.28.0", "0.29.0")
		writeFile(t, filepath.Join(dir, "attempt.json"), `{"from":`)
		if err := question(t, f); !errors.Is(err, update.ErrCannotTell) || !strings.Contains(err.Error(), dir) {
			t.Errorf("--unfinished = %v; want ErrCannotTell with %s", err, dir)
		}
	})
	t.Run("what says whose folder may be taken", func(t *testing.T) {
		f, place := wentBack(t, true)
		oldAttempt(t, f, "SECOND", "0.28.0", "0.29.0")
		marks, err := filepath.Glob(filepath.Join(place, ".widget-taken-*"))
		if err != nil || len(marks) != 1 {
			t.Fatalf("marks: %v, %v", marks, err)
		}
		writeFile(t, marks[0], `{"from":`)
		if err := question(t, f); !errors.Is(err, update.ErrCannotTell) || !strings.Contains(err.Error(), marks[0]) {
			t.Fatalf("--unfinished = %v; want ErrCannotTell with %s", err, marks[0])
		}
	})
}

// Wherever a readable mark counts as unfinished, the same mark damaged is one it
// cannot tell about: both answers look in the same folders.
func TestBothAnswersLookInTheSameFolders(t *testing.T) {
	for _, name := range []string{".widget-update-SECOND", ".widget-rollback"} {
		for _, where := range []string{"the place", "beside the data"} {
			t.Run(name+" in "+where, func(t *testing.T) {
				f, place := wentBack(t, true)
				f.updater.Running = "0.29.0"
				dir, mark := filepath.Join(place, name), "attempt.json"
				if where == "beside the data" {
					dir = filepath.Join(filepath.Dir(f.dataDir), name)
				}
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
				if err := update.MakePrivateDir(dir, f.updater.DataDirTrust); err != nil {
					t.Fatal(err)
				}
				content := `{"from":"0.28.0","to":"0.29.0"}`
				if name == ".widget-rollback" {
					mark, content = "point.json", `{"version":"0.28.0","replacedBy":"0.29.0","at":"2026-12-23T00:00:00Z"}`
					writeFile(t, filepath.Join(dir, "asked.json"), "{}")
				}
				writeFile(t, filepath.Join(dir, mark), content)
				if err := question(t, f); !errors.Is(err, update.ErrUnfinished) || !strings.Contains(err.Error(), dir) {
					t.Errorf("with a readable mark: %v; want ErrUnfinished with %s", err, dir)
				}
				writeFile(t, filepath.Join(dir, mark), content[:10])
				if err := question(t, f); !errors.Is(err, update.ErrCannotTell) || !strings.Contains(err.Error(), dir) {
					t.Errorf("with a damaged mark: %v; want ErrCannotTell with %s", err, dir)
				}
			})
		}
	}
	t.Run("a link", func(t *testing.T) {
		f, place := wentBack(t, true)
		elsewhere := oldAttempt(t, f, "SECOND", "0.28.0", "0.29.0")
		moved := filepath.Join(t.TempDir(), "elsewhere")
		if err := os.Rename(elsewhere, moved); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(moved, "attempt.json"), "{")
		if err := os.Symlink(moved, filepath.Join(place, ".widget-update-LINK")); err != nil {
			t.Fatal(err)
		}
		if err := question(t, f); err != nil {
			t.Errorf("--unfinished = %v; it read through a link", err)
		}
	})
}
