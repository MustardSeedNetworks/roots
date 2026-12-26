// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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

// An update, or a rollback, that a version with its folders beside the data
// directory left unfinished is finished, wherever it was cut.
func TestOldFoldersAreSettled(t *testing.T) {
	for _, tt := range []struct{ running, latest string }{{"0.28.0", "v0.29.0"}, {"0.29.0", ""}} {
		cuts, unfinished := 1, 0
		for ; ; cuts++ {
			f, place, cut := cutInTheOldPlace(t, tt.latest == "", cuts)
			if !cut {
				break
			}
			product, dir, trust := f.updater.Product, f.dataDir, f.updater.DataDirTrust
			// A rollback that got as far as the older release is that one's to finish.
			if tt.latest == "" && f.updater.Running != tt.running {
				continue
			}
			if update.Unfinished(product, dir, trust) {
				unfinished++
				f.updater.Source = fakeSource{err: errors.New("no network")}
				if _, err := f.updater.Run(t.Context()); err != nil && !errors.Is(err, update.ErrRolledBack) {
					t.Fatalf("cut after step %d: %v", cuts, err)
				}
			}
			if update.Unfinished(product, dir, trust) || update.CheckState(product, dir) != nil {
				t.Fatalf("cut after step %d: not settled; %v beside the data, %v in the place",
					cuts, folders(t, filepath.Dir(dir)), folders(t, place))
			}
		}
		if unfinished < 3 {
			t.Fatalf("only %d of %d cuts left something to finish", unfinished, cuts)
		}
	}
}

// cutInTheOldPlace stops an update, or a rollback, after cuts steps while the
// directory beside the data is still the place. From then on it is the old one.
func cutInTheOldPlace(t *testing.T, rollback bool, cuts int) (f *fixture, place string, cut bool) {
	t.Helper()
	f = newFixture(t, "0.28.0", "v0.29.0")
	place = oneLevelDown(t, f)
	before := "0.28.0"
	if rollback {
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		before, f.updater.Running = "0.29.0", "0.29.0"
		requestRollback(t, f.dataDir)
	}
	count := 0
	step := func() {
		if count++; count == cuts {
			panic(powerCut{})
		}
	}
	f.updater.Method = steppedMethod{f.method, step}
	if !cutAt(t, f.updater, step) {
		return f, place, false
	}
	// The older release that used this place made no record that an update began.
	there := rollbackDir(f)
	if err := os.Remove(filepath.Join(there, "begun.json")); err == nil {
		_ = os.Remove(there)
	}
	serviceOwns(t, f)
	f.updater.Method, f.updater.Running = f.method, afterCut(f, before)
	return f, place, true
}

// Only a folder of the running release's own update is taken. An administrator
// who knows another one moves it, and a later release then ends what was cut
// short.
func TestOldFoldersOfAnotherReleaseAreLeft(t *testing.T) {
	ended := 0
	for cuts := 1; ; cuts++ {
		f, place, cut := cutInTheOldPlace(t, false, cuts)
		if !cut {
			break
		}
		product, dir, trust := f.updater.Product, f.dataDir, f.updater.DataDirTrust
		if !update.Unfinished(product, dir, trust) {
			continue
		}
		writeFile(t, filepath.Join(dir, "installed"), "v0.30.0")
		f.updater.Running, f.updater.Source = "0.30.0", fakeSource{latest: "v0.30.0"}
		if err := f.updater.TakeOldFolders(); err != nil {
			t.Fatal(err)
		}
		left := folders(t, filepath.Dir(dir))
		if len(left) != 1 || folders(t, place) != nil {
			t.Fatalf("cut after step %d: %v beside the data, %v in the place; want it left", cuts, left, folders(t, place))
		}

		if err := os.Rename(filepath.Join(filepath.Dir(dir), left[0]), filepath.Join(place, left[0])); err != nil {
			t.Fatal(err)
		}
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) {
			t.Fatalf("cut after step %d: %v, want ErrSuperseded", cuts, err)
		}
		// Once the installation has begun, the copy from before it is kept.
		left = slices.DeleteFunc(folders(t, place), func(name string) bool { return name == replacedData })
		if update.Unfinished(product, dir, trust) || len(left) != 0 {
			t.Fatalf("cut after step %d: %v is left in the place", cuts, left)
		}
		ended++
	}
	if ended < 3 {
		t.Fatalf("only %d cuts left something to end", ended)
	}
}

// Old folders are taken once, and never over one that is in the place.
func TestOldFoldersAreTakenOnce(t *testing.T) {
	old := func(f *fixture) string { return filepath.Join(filepath.Dir(f.dataDir), ".widget-rollback") }
	// run is a run with nothing to install.
	run := func(t *testing.T, f *fixture) {
		t.Helper()
		f.updater.Source = fakeSource{latest: "v" + f.updater.Running}
		if err := f.updater.TakeOldFolders(); err != nil {
			t.Fatal(err)
		}
	}
	// leftBehind has the rollback point that the version with its folders beside
	// the data made, and a copy of it for later.
	leftBehind := func(t *testing.T) (f *fixture, place, aside string) {
		t.Helper()
		f = newFixture(t, "0.28.0", "v0.29.0")
		place = oneLevelDown(t, f)
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.updater.Running = "0.29.0"
		aside = filepath.Join(filepath.Dir(f.dataDir), "aside")
		if err := update.CopyState(old(f), aside); err != nil {
			t.Fatal(err)
		}
		serviceOwns(t, f)
		return f, place, aside
	}
	putBack := func(t *testing.T, f *fixture, aside string) {
		t.Helper()
		if err := os.Rename(aside, old(f)); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(old(f), "asked.json"), "{}")
		if update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) {
			t.Error("the folder that was put back counts as a rollback to finish")
		}
	}
	noRollback := func(t *testing.T, f *fixture) {
		t.Helper()
		f.method.calls = nil
		requestRollback(t, f.dataDir)
		if got, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrNoRollbackPoint) || len(f.method.calls) != 0 {
			t.Errorf("rollback = %q, %v, calls %v; want no point to go back to", got, err, f.method.calls)
		}
	}

	t.Run("after it was taken", func(t *testing.T) {
		f, place, aside := leftBehind(t)
		run(t, f)
		if err := os.RemoveAll(filepath.Join(place, ".widget-rollback")); err != nil { // it was used since
			t.Fatal(err)
		}
		putBack(t, f, aside)
		noRollback(t, f)
	})
	t.Run("after a run that found nothing", func(t *testing.T) {
		f, _, aside := leftBehind(t)
		if err := os.RemoveAll(old(f)); err != nil {
			t.Fatal(err)
		}
		run(t, f)
		putBack(t, f, aside)
		noRollback(t, f)
	})
	t.Run("a genuine one of another release on the first run", func(t *testing.T) {
		f, place, _ := leftBehind(t)
		f.updater.Running = "0.30.0" // its point restores 0.28.0 over 0.29.0
		run(t, f)
		if got := folders(t, place); got != nil {
			t.Errorf("%v arrived in the place", got)
		}
		noRollback(t, f)
	})
	t.Run("not while they cannot be listed", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can read any directory")
		}
		f, place, _ := leftBehind(t)
		home := filepath.Dir(f.dataDir)
		setMode(t, home, 0o333) // others may write it, so it is still not the place
		err := f.updater.TakeOldFolders()
		setMode(t, home, 0o700)
		if err == nil {
			t.Error("the run went on without having looked")
		}
		serviceOwns(t, f)
		run(t, f)
		if got := folders(t, place); len(got) != 1 {
			t.Errorf("the next run took %v, want the rollback point", got)
		}
	})
	t.Run("while its data is half replaced", func(t *testing.T) {
		f, _, aside := leftBehind(t)
		run(t, f)
		putBack(t, f, aside)
		writeFile(t, filepath.Join(f.dataDir, update.MixedName), "{}")
		f.method.calls = nil
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrStateMixed) || len(f.method.calls) != 0 {
			t.Errorf("Run = %v, calls %v; want it to change nothing", err, f.method.calls)
		} else if !strings.Contains(err.Error(), filepath.Join(f.dataDir, update.MixedName)) || strings.Contains(err.Error(), "sudo widget update") {
			t.Errorf("Run = %v; want it to name the file, not the command that refuses", err)
		}
	})
	t.Run("a folder in the place wins over the mark in the data", func(t *testing.T) {
		f, _, cut := cutInTheOldPlace(t, false, 5)
		if !cut {
			t.Fatal("not cut")
		}
		if err := f.updater.TakeOldFolders(); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(f.dataDir, update.MixedName), "{}")
		healthy := f.healthy
		f.healthy = func(version string) bool { // as the service, which does not start on it
			return update.CheckState(f.updater.Product, f.dataDir) == nil && healthy(version)
		}
		if _, err := f.updater.Run(t.Context()); err != nil && !errors.Is(err, update.ErrRolledBack) {
			t.Errorf("Run = %v, want it finished", err)
		}
		if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
			t.Error(err)
		}
	})
	t.Run("with a newer point in the place", func(t *testing.T) {
		f, place, aside := leftBehind(t)
		newer := filepath.Join(place, ".widget-rollback")
		if err := os.Mkdir(newer, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(newer, "newer"), "")
		if err := os.RemoveAll(old(f)); err != nil {
			t.Fatal(err)
		}
		putBack(t, f, aside)
		noRollback(t, f)
		if _, err := os.Lstat(filepath.Join(newer, "newer")); err != nil {
			t.Errorf("the newer folder was replaced: %v", err)
		}
	})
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
