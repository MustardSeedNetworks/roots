// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// replacedData is where the data an undoing replaced is kept.
const replacedData = ".widget-update-replaced-data"

// keptData is name in the data that was set aside, or empty.
func (f *fixture) keptData(name string) string {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(f.dataDir), replacedData, "data", name))
	if err != nil {
		return ""
	}
	return string(b)
}

// holdsSaved reports whether any copy in dir has body as widget.db.
func holdsSaved(dir, body string) bool {
	copies, _ := filepath.Glob(filepath.Join(dir, "*", "widget.db"))
	return slices.ContainsFunc(copies, func(path string) bool {
		b, _ := os.ReadFile(path)
		return string(b) == body
	})
}

func (f *fixture) unfinished() bool {
	return update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust)
}

// attemptDir is the folder of the update that is not finished.
func (f *fixture) attemptDir(t *testing.T) string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "attempt.json"))
	if err != nil || len(found) != 1 {
		t.Fatalf("unfinished updates = %v, %v; want one", found, err)
	}
	return filepath.Dir(found[0])
}

// installByHand puts version on as an administrator does, and the service saves
// saved on it.
func (f *fixture) installByHand(t *testing.T, version, saved string) {
	t.Helper()
	writeFile(t, filepath.Join(f.dataDir, "installed"), "v"+version)
	writeFile(t, filepath.Join(f.dataDir, "widget.db"), saved)
	f.updater.Running = version
	f.updater.Source = fakeSource{latest: "v" + version}
}

// undoneUnseen is an update to 0.29.0 that failed and was undone, where 0.28.0
// went back on and was not seen to come up either.
func undoneUnseen(t *testing.T) *fixture {
	t.Helper()
	f := beforeUpdate(t)
	f.healthy = func(string) bool { return false }
	if _, err := f.updater.Run(t.Context()); err == nil || errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want an update that could not be seen to be undone", err)
	}
	if f.read(t, "installed") != "v0.28.0" || !f.unfinished() {
		t.Fatalf("%s is on and unfinished = %v", f.read(t, "installed"), f.unfinished())
	}
	return f
}

// Once an update is undone the copy never replaces the data again, whatever an
// administrator installs then. If that comes up the attempt is over. If not, it
// stays open, with the copy, for the administrator.
func TestAnUndoneUpdateNeverReplacesTheDataAgain(t *testing.T) {
	for _, version := range []string{"0.27.0", "0.28.0", "0.29.0", "0.30.0", "dev"} {
		for _, healthy := range []bool{true, false} {
			name := version
			if !healthy {
				name += " does not come up"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := undoneUnseen(t)
				work := f.attemptDir(t)
				f.healthy = func(string) bool { return healthy }
				// The boot run, and then the nightly ones.
				for _, saved := range []string{"first", "second", "third", "fourth"} {
					f.installByHand(t, version, saved)
					_, err := f.updater.Run(t.Context())
					if got := f.read(t, "widget.db"); got != saved {
						t.Fatalf("widget.db = %q, want %q; Run = %v", got, saved, err)
					}
					if got := f.read(t, "installed"); got != "v"+version {
						t.Fatalf("%s was installed over v%s; Run = %v", got, version, err)
					}
					if f.unfinished() == healthy {
						t.Fatalf("unfinished = %v after %v", f.unfinished(), err)
					}
					if !healthy {
						if err == nil || errors.Is(err, update.ErrRolledBack) || errors.Is(err, update.ErrSuperseded) || !strings.Contains(err.Error(), work) {
							t.Fatalf("Run = %v, want the failure and where the copy is", err)
						}
						if b, readErr := os.ReadFile(filepath.Join(work, "state", "widget.db")); string(b) != "results" {
							t.Fatalf("the copy holds %q, %v", b, readErr)
						}
					}
				}
				switch left := f.leftovers(t); {
				case !healthy:
				case version == "0.29.0" || version == "0.30.0": // the one that was undone, or a later one
					if len(left) != 0 {
						t.Errorf("left behind %v", left)
					}
				default:
					f.assertOnlyTheRecordIsLeft(t)
				}
				if healthy && published(f) {
					t.Error("a rollback to the old copy is offered")
				}
			})
		}
	}
}

// An undoing can be cut off anywhere, and the same release installed again before
// it is finished. If that comes up on whole data it stays. If not, the undoing goes
// on, and what was saved is set aside. Either way nothing that was saved is lost.
func TestAReleaseInstalledDuringAnUndoingLosesNothing(t *testing.T) {
	for name, tc := range map[string]struct{ healthy, noExchange bool }{
		"it comes up":                  {healthy: true},
		"it comes up, no exchange":     {healthy: true, noExchange: true},
		"it does not come up":          {},
		"it does not, and no exchange": {noExchange: true},
	} {
		t.Run(name, func(t *testing.T) {
			sameOnWindows(t)
			t.Parallel()
			kept, undone, left := 0, 0, 0
			for steps := 1; ; steps++ {
				f := failingUpdate(t)
				if tc.noExchange {
					update.SetNoExchange(f.updater)
				}
				count := 0
				stepped := steppedMethod{fakeMethod: f.method}
				stepped.step = func() {
					if count++; count == steps {
						panic(powerCut{})
					}
				}
				f.updater.Method = stepped
				if !cutAt(t, f.updater, stepped.step) {
					break
				}
				f.updater.Method = f.method
				if !f.unfinished() || update.CheckState(f.updater.Product, f.dataDir) != nil {
					continue // a service that starts here saves nothing
				}
				if f.untouched() {
					continue // TestAReleaseInstalledAfterACutBeforeTheInstallationStays
				}
				f.installByHand(t, "0.29.0", "saved by hand")
				f.healthy = func(version string) bool { return version == "0.28.0" || tc.healthy }
				_, err := f.updater.Run(t.Context())
				live, aside := f.read(t, "widget.db"), holdsSaved(filepath.Join(filepath.Dir(f.dataDir), replacedData), "saved by hand")
				switch installed := f.read(t, "installed"); {
				case live != "saved by hand" && !aside:
					t.Errorf("widget.db = %q and what was saved is not set aside; %v", live, err)
				case tc.healthy && (installed != "v0.29.0" || live != "saved by hand" || f.unfinished()):
					t.Errorf("on %s with %q, unfinished = %v; %v", installed, live, f.unfinished(), err)
				case installed == "v0.29.0" && tc.healthy:
					kept++
				case installed == "v0.28.0" && live == "results" && !f.unfinished():
					undone++
				case installed == "v0.29.0" && live == "saved by hand" && f.unfinished():
					left++ // the undoing was over
				default:
					t.Errorf("on %s with %q, unfinished = %v; %v", installed, live, f.unfinished(), err)
				}
				if aside && live != "saved by hand" && !strings.Contains(err.Error(), replacedData) {
					t.Errorf("Run = %v, and does not say where the data is", err)
				}
				if tc.healthy {
					// The folder is the rollback point now, and nothing in it says that a
					// rollback has begun.
					f.updater.Source = fakeSource{latest: "v0.29.0"}
					if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrNotNewer) {
						t.Errorf("the next run = %v, want ErrNotNewer", err)
					}
				}
				if t.Failed() {
					t.Fatalf("cut after step %d; calls %v", steps, f.method.calls)
				}
			}
			if tc.healthy && kept == 0 || !tc.healthy && (undone == 0 || left == 0) {
				t.Errorf("%d kept, %d undone, %d left alone: the test is not cutting where it thinks", kept, undone, left)
			}
		})
	}
}

// setAsideEarlier has data of an earlier update set aside.
func (f *fixture) setAsideEarlier(t *testing.T) string {
	t.Helper()
	older := filepath.Join(filepath.Dir(f.dataDir), replacedData)
	if err := errors.Join(update.MakePrivateDir(older, f.updater.DataDirTrust), os.Mkdir(filepath.Join(older, "data"), 0o700)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(older, "data", "widget.db"), "from an earlier update")
	return older
}

// assertOneIsWhole fails if a cut after step left neither the earlier data nor all of the
// newer that takes its place.
func (f *fixture) assertOneIsWhole(t *testing.T, step int) {
	t.Helper()
	older := filepath.Join(filepath.Dir(f.dataDir), replacedData)
	if b, err := os.ReadFile(filepath.Join(older, "data", "widget.db")); err == nil && string(b) == "from an earlier update" {
		return
	}
	for _, place := range []string{older, older + ".new"} {
		_, notAbout := os.Lstat(filepath.Join(place, "about.json"))
		if copies, _ := filepath.Glob(filepath.Join(place, "*", "widget.db")); notAbout == nil && len(copies) != 0 {
			return
		}
	}
	t.Errorf("cut after step %d: neither the earlier data nor the newer are whole", step)
}

// The power can fail while the replaced data is set aside. It is there after the
// next run, and there is never more than the newest.
func TestReplacedDataIsSetAsideOnce(t *testing.T) {
	for steps := 1; ; steps++ {
		f := failingUpdate(t)
		older := f.setAsideEarlier(t)
		failing := f.healthy
		f.healthy = func(version string) bool {
			if version == "0.29.0" {
				writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved by 0.29.0")
			}
			return failing(version)
		}
		count := 0
		stepped := steppedMethod{fakeMethod: f.method}
		stepped.step = func() {
			if count++; count == steps {
				panic(powerCut{})
			}
		}
		f.updater.Method = stepped
		cut := cutAt(t, f.updater, stepped.step)
		f.updater.Method = f.method
		f.assertOneIsWhole(t, steps)
		if cut {
			f.updater.Running = afterCut(f, "0.28.0")
			f.updater.Source = fakeSource{latest: "v" + f.updater.Running}
			_, _ = f.updater.Run(t.Context())
		}
		want := "saved by 0.29.0"
		if !slices.Contains(f.method.calls, "apply v0.29.0") {
			want = "from an earlier update"
		}
		// Once an installation has begun, the copy from before it takes the older one's place.
		if _, before := f.dataBefore(); before != "" && !slices.Contains(f.method.calls, "apply v0.29.0") {
			want = ""
		}
		if got := f.keptData("widget.db"); got != want {
			t.Errorf("cut after step %d: %q was set aside, want %q; calls %v", steps, got, want, f.method.calls)
		}
		copies, err := filepath.Glob(older + "*")
		if err != nil || len(copies) != 1 {
			t.Errorf("cut after step %d: %v are kept, %v; want one", steps, copies, err)
		}
		if t.Failed() || !cut {
			return
		}
	}
}

// Nothing settles an update's folder without a mark, and nothing removes it: it may
// hold a copy somebody wants.
func TestAFolderWithoutAMarkChangesNothing(t *testing.T) {
	f := undoneUnseen(t)
	work := f.attemptDir(t)
	for _, mark := range []string{"attempt.json", "restored.json", "reinstalled.json"} {
		if err := os.Remove(filepath.Join(work, mark)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(filepath.Join(work, "state.restoring")); err != nil {
		t.Fatal(err)
	}
	f.healthy = func(string) bool { return true }
	for _, version := range []string{"0.29.0", "0.30.0"} {
		f.installByHand(t, version, "saved by "+version)
		for range 2 {
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrNotNewer) {
				t.Errorf("on %s: Run = %v, want ErrNotNewer", version, err)
			}
		}
		if got := f.read(t, "widget.db"); got != "saved by "+version {
			t.Errorf("on %s: widget.db = %q", version, got)
		}
	}
	// The next update goes ahead beside it, and can be undone.
	f.updater.Source = fakeSource{latest: "v0.31.0"}
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.31.0" {
		t.Errorf("the next update = %q, %v", got, err)
	}
	if got := f.read(t, "widget.db"); got != "saved by 0.30.0" {
		t.Errorf("after the next update widget.db = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(work, "state")); err != nil {
		t.Errorf("the folder was cleared: %v", err)
	}
}

// A rollback is cut off anywhere, or fails and so does going forward again. Then
// either release is installed by hand and saves. Nothing it saved is lost.
func TestAReleaseInstalledDuringARollbackLosesNothing(t *testing.T) {
	for name, start := range map[string]func(*testing.T) *fixture{
		"rollback": askedToRollBack, "rollback that fails": failingRollback,
	} {
		for _, version := range []string{"0.27.0", "0.28.0", "0.29.0"} {
			for _, healthy := range []bool{true, false} {
				if !healthy && name == "rollback" {
					continue // a rollback that fails goes through the same steps first
				}
				sub := name + ", " + version
				if !healthy {
					sub += " does not come up"
				}
				t.Run(sub, func(t *testing.T) {
					t.Parallel()
					stayed := 0
					for steps := 1; ; steps++ {
						f := start(t)
						count := 0
						stepped := steppedMethod{fakeMethod: f.method}
						stepped.step = func() {
							if count++; count == steps {
								panic(powerCut{})
							}
						}
						f.updater.Method = stepped
						if !cutAt(t, f.updater, stepped.step) {
							break
						}
						f.updater.Method = f.method
						if !f.unfinished() || update.CheckState(f.updater.Product, f.dataDir) != nil {
							continue
						}
						f.installByHand(t, version, "saved by hand")
						f.updater.BeforeForward = nil
						f.healthy = func(v string) bool { return v != version || healthy }
						_, err := f.updater.Run(t.Context())
						live := f.read(t, "widget.db")
						// A copy that is still in the rollback folder is not lost either.
						if aside := filepath.Join(filepath.Dir(f.dataDir), replacedData); live != "saved by hand" &&
							!holdsSaved(aside, "saved by hand") && !holdsSaved(rollbackDir(f), "saved by hand") {
							t.Fatalf("cut after step %d: widget.db = %q and what was saved is gone; %v; calls %v",
								steps, live, err, f.method.calls)
						}
						if f.read(t, "installed") == "v"+version && live == "saved by hand" {
							stayed++
						}
					}
					if stayed == 0 && healthy {
						t.Error("the installed release never stayed")
					}
				})
			}
		}
	}
}

var errDiskFull = errors.New("no space left on device")

// fullDisk fails every copy whose name begins with name.
func fullDisk(name string) func(string) error {
	return func(path string) error {
		if strings.HasPrefix(filepath.Base(path), name) {
			return errDiskFull
		}
		return nil
	}
}

// cutWhen runs f's update and cuts it off once at says so.
func cutWhen(t *testing.T, f *fixture, at func() bool) {
	t.Helper()
	stepped := steppedMethod{fakeMethod: f.method}
	stepped.step = func() {
		if at() {
			panic(powerCut{})
		}
	}
	f.updater.Method = stepped
	if !cutAt(t, f.updater, stepped.step) {
		t.Fatal("the run was not cut off")
	}
	f.updater.Method = f.method
}

// An undoing is cut off once the data is back and before the old package is. The
// new release then comes up on that data and stays: nothing replaces the data once
// more, and the outcome is no plain success.
func TestANewReleaseOnOlderDataSaysSo(t *testing.T) {
	f := failingUpdate(t)
	failing := f.healthy
	f.healthy = func(version string) bool {
		if version == "0.29.0" {
			writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved by 0.29.0")
		}
		return failing(version)
	}
	cutWhen(t, f, func() bool {
		restored, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "restored.json"))
		return err == nil && len(restored) == 1
	})
	if got := f.read(t, "widget.db"); got != "results" {
		t.Fatalf("widget.db = %q, want the data from before the update", got)
	}
	f.healthy = func(string) bool { return true }
	// The settle, the boot run and a nightly one.
	for run, saved := range []string{"first", "second", "third"} {
		f.installByHand(t, "0.29.0", saved)
		got, err := f.updater.Run(t.Context())
		if run == 0 {
			if got != "" || !errors.Is(err, update.ErrSuperseded) ||
				!strings.Contains(err.Error(), "on the data from before the update") || !strings.Contains(err.Error(), replacedData) {
				t.Errorf("Run = %q, %v, want what data 0.29.0 is on and where the other is", got, err)
			}
			if st := update.StatusFor(time.Now(), "0.29.0", got, err); st.Outcome == update.OutcomeInstalled {
				t.Errorf("the status is %q", st.Outcome)
			}
		} else if !errors.Is(err, update.ErrNotNewer) {
			t.Errorf("run %d = %v, want ErrNotNewer", run+1, err)
		}
		if live := f.read(t, "widget.db"); live != saved || f.read(t, "installed") != "v0.29.0" || f.unfinished() {
			t.Errorf("run %d: %s with %q, unfinished = %v", run+1, f.read(t, "installed"), live, f.unfinished())
		}
	}
	if got := f.keptData("widget.db"); got != "saved by 0.29.0" {
		t.Errorf("%q is kept", got)
	}
	if _, err := os.Lstat(filepath.Join(f.dataDir, update.LiveName)); err == nil {
		t.Error("the mark of the older data is left")
	}
}

// Without a copy of the live data it is not replaced. The one exception is the
// update run itself, while the new release has never answered.
func TestNoCopyNoUndoing(t *testing.T) {
	t.Run("never answered", func(t *testing.T) {
		f := failingUpdate(t)
		update.SetFault(f.updater, fullDisk("current"))
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) || f.read(t, "widget.db") != "results" {
			t.Errorf("Run = %v with %q, want the update undone", err, f.read(t, "widget.db"))
		}
	})
	t.Run("answered and then restarted", func(t *testing.T) {
		f := beforeUpdate(t)
		f.healthy = func(version string) bool {
			if version == "0.29.0" {
				writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved")
				f.method.restarts++
			}
			return true
		}
		update.SetFault(f.updater, fullDisk("current"))
		_, err := f.updater.Run(t.Context())
		if !errors.Is(err, errDiskFull) || f.read(t, "widget.db") != "saved" || !f.unfinished() {
			t.Errorf("Run = %v with %q", err, f.read(t, "widget.db"))
		}
	})
	t.Run("answered and then a later step failed", func(t *testing.T) {
		f := beforeUpdate(t)
		f.healthy = func(version string) bool {
			if version == "0.29.0" {
				writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved")
				f.method.restartsErr = context.DeadlineExceeded
			}
			return true
		}
		update.SetFault(f.updater, fullDisk("current"))
		_, err := f.updater.Run(t.Context())
		if !errors.Is(err, errDiskFull) || f.read(t, "widget.db") != "saved" || !f.unfinished() {
			t.Errorf("Run = %v with %q", err, f.read(t, "widget.db"))
		}
	})
	t.Run("a later run", func(t *testing.T) {
		f := failingUpdate(t)
		cutWhen(t, f, func() bool { return slices.Contains(f.method.calls, "apply v0.29.0") })
		f.installByHand(t, "0.29.0", "saved")
		update.SetFault(f.updater, fullDisk("current"))
		for range 3 {
			_, err := f.updater.Run(t.Context())
			if !errors.Is(err, errDiskFull) || f.read(t, "widget.db") != "saved" || !f.unfinished() {
				t.Fatalf("Run = %v with %q", err, f.read(t, "widget.db"))
			}
		}
		update.SetFault(f.updater, nil)
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) || f.keptData("widget.db") != "saved" {
			t.Errorf("with room again, Run = %v and %q is kept", err, f.keptData("widget.db"))
		}
	})
	for name, how := range swaps {
		t.Run("once more after a cut, "+name, func(t *testing.T) {
			f := failingUpdate(t)
			how(f.updater)
			cutWhen(t, f, f.olderIsLive)
			f.installByHand(t, "0.29.0", "saved")
			update.SetFault(f.updater, fullDisk("since-"))
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, errDiskFull) || f.read(t, "widget.db") != "saved" {
				t.Errorf("Run = %v with %q", err, f.read(t, "widget.db"))
			}
		})
	}
}

// swaps are the ways the older data goes live: in one step, or by entry, as on Windows.
var swaps = map[string]func(*update.Updater){"swapped": func(*update.Updater) {}, "no exchange": update.SetNoExchange}

// olderIsLive reports that an undoing has put the older data back whole. Before
// that a release refuses to start on it, so nothing can have been saved to it.
func (f *fixture) olderIsLive() bool {
	_, err := os.Lstat(filepath.Join(f.dataDir, update.LiveName))
	return err == nil && update.CheckState(f.updater.Product, f.dataDir) == nil
}

// An undoing that keeps being cut off stops in the end, keeps every copy and says
// what to do. With one copy gone it goes on.
func TestAnUndoingThatIsAlwaysCutOffStops(t *testing.T) {
	for name, how := range swaps {
		t.Run(name, func(t *testing.T) { alwaysCutOff(t, how) })
	}
}

func alwaysCutOff(t *testing.T, how func(*update.Updater)) {
	t.Helper()
	f := failingUpdate(t)
	how(f.updater)
	cutWhen(t, f, f.olderIsLive)
	work := f.attemptDir(t)
	saved := []string{"first", "second", "third", "fourth"}
	for _, body := range saved[:3] {
		f.installByHand(t, "0.29.0", body)
		if err := os.Remove(filepath.Join(f.dataDir, update.LiveName)); err != nil {
			t.Fatal(err)
		}
		cutWhen(t, f, f.olderIsLive)
	}
	f.installByHand(t, "0.29.0", saved[3])
	_, err := f.updater.Run(t.Context())
	if err == nil || f.read(t, "widget.db") != saved[3] {
		t.Fatalf("Run = %v with %q, want the data left alone", err, f.read(t, "widget.db"))
	}
	for _, want := range []string{work, "since-1", "since-3", "update", "stays stopped"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v does not name %q", err, want)
		}
	}
	for _, body := range saved[:3] {
		if !holdsSaved(work, body) {
			t.Errorf("the copy with %q is gone", body)
		}
	}
	if err = os.RemoveAll(filepath.Join(work, "since-2")); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(filepath.Dir(f.dataDir), replacedData)
	if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) || !holdsSaved(kept, saved[3]) || !holdsSaved(kept, saved[0]) {
		t.Errorf("Run = %v, and not every copy is in %s", err, kept)
	}
}

// A rollback whose replaced data cannot be moved keeps its point, so that nothing
// takes that copy for another rollback's. The next run ends it.
func TestARollbackStaysOpenUntilTheReplacedDataIsMoved(t *testing.T) {
	f := askedToRollBack(t)
	newer := f.read(t, "widget.db")
	update.SetFault(f.updater, fullDisk(replacedData))
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), rollbackDir(f)) || !pointExists(f) || !holdsSaved(rollbackDir(f), newer) {
		t.Fatalf("Run = %v, the point is there: %v", err, pointExists(f))
	}
	writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved by 0.28.0")
	f.updater.Running = "0.28.0"
	update.SetFault(f.updater, nil)
	if got, runErr := f.updater.Run(t.Context()); runErr != nil || got != "0.28.0" || pointExists(f) {
		t.Errorf("the next run = %q, %v", got, runErr)
	}
	if got := f.read(t, "widget.db"); got != "saved by 0.28.0" || f.keptData("widget.db") != newer {
		t.Errorf("widget.db = %q and %q is kept, want %q", got, f.keptData("widget.db"), newer)
	}
}

// The same for the two other ways a rollback ends: another release was installed
// over one that was cut short, or it failed and the newer release went back on.
func TestTheOtherEndsOfARollbackStayOpenToo(t *testing.T) {
	kept := func(f *fixture) string { return filepath.Join(filepath.Dir(f.dataDir), replacedData) }
	t.Run("another release installed", func(t *testing.T) {
		f := askedToRollBack(t)
		newer := f.read(t, "widget.db")
		cutWhen(t, f, func() bool { return slices.Contains(f.method.calls, "reapply v0.28.0") })
		f.installByHand(t, "0.30.0", "saved")
		update.SetFault(f.updater, fullDisk(replacedData))
		_, err := f.updater.Run(t.Context())
		if err == nil || errors.Is(err, update.ErrSuperseded) || !holdsSaved(rollbackDir(f), newer) || !f.unfinished() {
			t.Fatalf("Run = %v", err)
		}
		writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved later")
		update.SetFault(f.updater, nil)
		if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) || f.unfinished() || !holdsSaved(kept(f), newer) {
			t.Errorf("the next run = %v", err)
		}
		if got := f.read(t, "widget.db"); got != "saved later" || f.read(t, "installed") != "v0.30.0" {
			t.Errorf("%s with %q", f.read(t, "installed"), got)
		}
	})
	t.Run("gone forward", func(t *testing.T) {
		f := askedToRollBack(t)
		f.healthy = func(version string) bool {
			if version == "0.28.0" {
				writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved by 0.28.0")
			}
			return version != "0.28.0"
		}
		update.SetFault(f.updater, fullDisk(replacedData))
		_, err := f.updater.Run(t.Context())
		if err == nil || !strings.Contains(err.Error(), "0.28.0 could not be confirmed to run") || !holdsSaved(rollbackDir(f), "saved by 0.28.0") || !f.unfinished() {
			t.Fatalf("Run = %v", err)
		}
		f.installByHand(t, "0.29.0", "saved later")
		update.SetFault(f.updater, nil)
		if _, err = f.updater.Run(t.Context()); f.unfinished() || !holdsSaved(kept(f), "saved by 0.28.0") {
			t.Errorf("the next run = %v", err)
		}
		if got := f.read(t, "widget.db"); got != "saved later" || f.read(t, "installed") != "v0.29.0" {
			t.Errorf("%s with %q", f.read(t, "installed"), got)
		}
	})
}

// The mark of an undoing that is over can stay behind. The next update is not
// taken for one on older data because of it.
func TestAnOldMarkSaysNothingAboutTheNextUpdate(t *testing.T) {
	f := beforeUpdate(t)
	writeFile(t, filepath.Join(f.dataDir, update.LiveName), `{"state":"older"}`)
	cutWhen(t, f, func() bool { return slices.Contains(f.method.calls, "apply v0.29.0") })
	f.installByHand(t, "0.29.0", "saved")
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" || f.read(t, "widget.db") != "saved" {
		t.Errorf("Run = %q, %v with %q", got, err, f.read(t, "widget.db"))
	}
	if _, err := os.Lstat(filepath.Join(f.dataDir, update.LiveName)); err == nil {
		t.Error("the old mark is still there")
	}
}

// What is under the name the replaced data is moved by, and is not this attempt's,
// is not used.
func TestAForeignFolderIsNotTakenForTheReplacedData(t *testing.T) {
	for name, plant := range map[string]func(*testing.T, *fixture, string){
		"open to others": func(t *testing.T, _ *fixture, next string) {
			if err := os.Mkdir(next, 0o750); err != nil {
				t.Fatal(err)
			}
		},
		"a link": func(t *testing.T, _ *fixture, next string) {
			if err := os.Symlink(t.TempDir(), next); err != nil {
				t.Skip(err)
			}
		},
		"another attempt's": func(t *testing.T, f *fixture, next string) {
			if err := errors.Join(update.MakePrivateDir(next, f.updater.DataDirTrust), os.Mkdir(filepath.Join(next, "data"), 0o700)); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(next, "data", "widget.db"), "foreign")
			writeFile(t, filepath.Join(next, "about.json"), `{"at":"2026-01-02T03:04:05Z","release":"0.29.0"}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := failingUpdate(t)
			next := filepath.Join(filepath.Dir(f.dataDir), replacedData+".new")
			plant(t, f, next)
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
				t.Fatal(err)
			}
			info, err := os.Lstat(filepath.Dir(next) + "/" + replacedData)
			if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
				t.Errorf("the replaced data is in %v, %v", info, err)
			}
			if got := f.keptData("widget.db"); got != "results" {
				t.Errorf("%q is kept", got)
			}
			if _, err = os.Lstat(next); err == nil {
				t.Error("the foreign folder is still there")
			}
		})
	}
}

// Without room for the copies nothing is asked of the network and the service goes
// on, on whichever file system they would be.
func TestNoRoomForTheCopies(t *testing.T) {
	f := beforeUpdate(t)
	writeFile(t, filepath.Join(f.dataDir, "big"), strings.Repeat("x", 4<<20))
	update.SetFreeSpace(f.updater, 395<<20)
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "395 MB free") || !strings.Contains(err.Error(), "needs 397 MB") ||
		!strings.Contains(err.Error(), "free at least 2 MB more") {
		t.Errorf("Run = %v, want the room there is and the room needed", err)
	}
	if len(f.method.calls) != 0 || len(f.leftovers(t)) != 0 || f.unfinished() {
		t.Errorf("calls %v, left behind %v", f.method.calls, f.leftovers(t))
	}
	update.SetFreeSpace(f.updater, 397<<20)
	if _, err = f.updater.Run(t.Context()); err != nil {
		t.Errorf("with room, Run = %v", err)
	}
	requestRollback(t, f.dataDir)
	f.updater.Running, f.method.calls = "0.29.0", nil
	update.SetFreeSpace(f.updater, 11<<20)
	if _, err = f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "11 MB free") || len(f.method.calls) != 0 {
		t.Errorf("a rollback without room = %v; calls %v", err, f.method.calls)
	}
	// The way back needs the copies and nothing to spare.
	requestRollback(t, f.dataDir)
	update.SetFreeSpace(f.updater, 17<<20)
	if got, runErr := f.updater.Run(t.Context()); runErr != nil || got != "0.28.0" {
		t.Errorf("a rollback that just fits = %q, %v; want 0.28.0", got, runErr)
	}
}

// changing is the way of installing whose new release changes the data as it starts.
type changing struct {
	steppedMethod
	f *fixture
	t *testing.T
}

func (m changing) Start(ctx context.Context) error {
	if afterCut(m.f, "0.28.0") == "0.29.0" {
		writeFile(m.t, filepath.Join(m.f.dataDir, "widget.db"), "changed by 0.29.0")
	}
	return m.steppedMethod.Start(ctx)
}

// cutChanging runs f's updater up to the nth step, with a new release that changes the data.
func (f *fixture) cutChanging(t *testing.T, n int) bool {
	t.Helper()
	count := 0
	step := func() {
		if count++; count == n {
			panic(powerCut{})
		}
	}
	f.updater.Method = changing{steppedMethod{f.method, step}, f, t}
	cut := cutAt(t, f.updater, step)
	f.updater.Method = f.method
	return cut
}

// changedAndCut is an update cut off once the new release has changed the data. from is the
// first step to try and becomes the one that did it.
func changedAndCut(t *testing.T, from *int) *fixture {
	t.Helper()
	for ; ; *from++ {
		f := beforeUpdate(t)
		if !f.cutChanging(t, *from) {
			t.Fatal("no cut came after the new release had changed the data")
		}
		if f.read(t, "widget.db") != "results" {
			return f
		}
	}
}

func (f *fixture) dataBefore() (path, body string) {
	path = filepath.Join(filepath.Dir(f.dataDir), replacedData, "before")
	b, _ := os.ReadFile(filepath.Join(path, "widget.db"))
	return path, string(b)
}

// Someone puts another release on by hand after an update was cut off, and it comes up.
// The data stay as they are. The copy from before the update is kept, unless the new
// release never went on or that copy is what is live.
func TestTheCopyFromBeforeAnUpdateIsKept(t *testing.T) {
	for _, version := range []string{"0.27.0", "0.28.0", "0.30.0"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			kept, dropped := 0, 0
			for steps := 1; ; steps++ {
				f := failingUpdate(t)
				if !f.cutChanging(t, steps) {
					break
				}
				if !f.unfinished() || update.CheckState(f.updater.Product, f.dataDir) != nil {
					continue
				}
				_, err := os.Lstat(filepath.Join(f.attemptDir(t), "restored.json"))
				wentLive := err == nil
				live := f.read(t, "widget.db")
				f.installByHand(t, version, live)
				f.healthy = func(string) bool { return true }
				_, err = f.updater.Run(t.Context())
				if got := f.read(t, "widget.db"); got != live || f.unfinished() {
					t.Errorf("widget.db = %q, want %q; unfinished = %v; %v", got, live, f.unfinished(), err)
				}
				path, before := f.dataBefore()
				switch {
				case !slices.Contains(f.method.calls, "apply v0.29.0") && before == "", wentLive && before == "":
					dropped++
				case before == "results" && strings.Contains(err.Error(), path) && !wentLive:
					kept++
				default:
					t.Errorf("before = %q, the copy went live = %v; %v", before, wentLive, err)
				}
				if t.Failed() {
					t.Fatalf("cut after step %d; calls %v", steps, f.method.calls)
				}
			}
			if kept == 0 || dropped == 0 {
				t.Errorf("%d kept, %d dropped: the test is not cutting where it thinks", kept, dropped)
			}
		})
	}
}

// The new release had begun to serve, and its undoing waits for room. When someone puts
// another release on by hand, what was saved since the update is in the data that stay, so
// the message must not send anyone to the copy for it.
func TestTheCopyFromBeforeIsKeptAfterARefusedUndo(t *testing.T) {
	f := markedAndCut(t, func(f *fixture) {
		if err := f.answer(); err != nil {
			t.Error(err)
		}
	})
	want := f.read(t, "widget.db")
	f.noCopies()
	f.healthy = func(version string) bool { return version != "0.29.0" }
	_, err := f.updater.Run(t.Context())
	f.assertWentBack(t, err, false)
	folder := f.attemptDir(t)
	if _, err = os.Lstat(filepath.Join(folder, "served.json")); err != nil {
		t.Fatalf("the undoing did not note that the release had begun to serve: %v", err)
	}
	copied, err := os.ReadFile(filepath.Join(folder, "state", "widget.db"))
	if err != nil {
		t.Fatal(err)
	}

	f.installByHand(t, "0.30.0", want)
	_, err = f.updater.Run(t.Context())
	if got := f.read(t, "widget.db"); got != want || f.unfinished() {
		t.Errorf("widget.db = %q, want %q; unfinished = %v", got, want, f.unfinished())
	}
	path, before := f.dataBefore()
	if before != string(copied) || !strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "not in the data that is live") {
		t.Errorf("before = %q, want %q; %v", before, copied, err)
	}
	if _, err = os.Lstat(folder); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the folder of the update is still there: %v", err)
	}
}

// The copy moves while the update is still open. After a cut there no run may look for it
// where it was, or replace the data, whatever is installed then and whether it comes up.
func TestACutWhileTheCopyFromBeforeMoves(t *testing.T) {
	for _, version := range []string{"0.28.0", "0.29.0"} {
		for _, healthy := range []bool{true, false} {
			t.Run(version+" comes up "+strconv.FormatBool(healthy), func(t *testing.T) {
				t.Parallel()
				moved, changed := 0, 1
				for steps := 1; ; steps++ {
					f := changedAndCut(t, &changed)
					f.installByHand(t, "0.28.0", "changed by 0.29.0")
					f.setAsideEarlier(t)
					cut := f.cutChanging(t, steps)
					f.assertOneIsWhole(t, steps)
					if !cut {
						break
					}
					if !f.unfinished() {
						continue
					}
					if _, err := os.Lstat(filepath.Join(f.attemptDir(t), "state")); err == nil {
						continue
					}
					moved++
					f.installByHand(t, version, "saved since")
					f.healthy = func(string) bool { return healthy }
					_, err := f.updater.Run(t.Context())
					if got := f.read(t, "widget.db"); got != "saved since" || f.unfinished() == healthy {
						t.Fatalf("cut after step %d: widget.db = %q, unfinished = %v; %v", steps, got, f.unfinished(), err)
					}
					copies, _ := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), replacedData+"*", "before", "widget.db"))
					if len(copies) != 1 {
						t.Fatalf("cut after step %d: %v are kept, want one; %v", steps, copies, err)
					}
					if b, _ := os.ReadFile(copies[0]); string(b) != "results" || !strings.Contains(err.Error(), filepath.Dir(copies[0])) {
						t.Fatalf("cut after step %d: %s holds %q; %v", steps, copies[0], b, err)
					}
				}
				if moved == 0 {
					t.Error("no cut came after the copy had moved")
				}
			})
		}
	}
}

// What cannot be moved stays where it is, and the message says where.
func TestTheCopyFromBeforeThatCannotMoveStays(t *testing.T) {
	first := 1
	f := changedAndCut(t, &first)
	state := filepath.Join(f.attemptDir(t), "state")
	f.installByHand(t, "0.28.0", "changed by 0.29.0")
	update.SetFault(f.updater, func(path string) error {
		if strings.Contains(path, replacedData) {
			return errors.New("no")
		}
		return nil
	})
	_, err := f.updater.Run(t.Context())
	b, _ := os.ReadFile(filepath.Join(state, "widget.db"))
	if string(b) != "results" || err == nil || !strings.Contains(err.Error(), state) {
		t.Errorf("%s holds %q; Run = %v", state, b, err)
	}
	if got := f.read(t, "widget.db"); got != "changed by 0.29.0" {
		t.Errorf("widget.db = %q", got)
	}
}

// The note that the new release was being installed goes only once the update is closed.
// While it is open, that note says that the copy from before is of use.
func TestAnUpdateThatCannotBeClosedKeepsTheCopyFromBefore(t *testing.T) {
	f := beforeUpdate(t)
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
		t.Fatalf("Run = %v; unfinished = %v, want an update that could not be closed", err, f.unfinished())
	}
	if _, err := os.Lstat(filepath.Join(folder, "installing.json")); err != nil {
		t.Errorf("the open update does not say that the release was being installed: %v", err)
	}

	f.installByHand(t, "0.28.0", "changed by 0.29.0")
	_, err := f.updater.Run(t.Context())
	path, before := f.dataBefore()
	if before != "results" || err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("before = %q; %v", before, err)
	}
	if got := f.read(t, "widget.db"); got != "changed by 0.29.0" || f.unfinished() {
		t.Errorf("widget.db = %q, unfinished = %v", got, f.unfinished())
	}
}

// Somebody removed the copy: nothing is set aside, and no message says that something is.
func TestACopyFromBeforeThatIsGoneIsNotNamed(t *testing.T) {
	first := 1
	f := changedAndCut(t, &first)
	if err := os.RemoveAll(filepath.Join(f.attemptDir(t), "state")); err != nil {
		t.Fatal(err)
	}
	f.installByHand(t, "0.28.0", "changed by 0.29.0")
	_, err := f.updater.Run(t.Context())
	if err == nil || strings.Contains(err.Error(), "is kept in") {
		t.Errorf("Run = %v", err)
	}
	if got := f.read(t, "widget.db"); got != "changed by 0.29.0" || f.unfinished() {
		t.Errorf("widget.db = %q, unfinished = %v", got, f.unfinished())
	}
	path, _ := f.dataBefore()
	if _, err = os.Lstat(filepath.Dir(path)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is there: %v", filepath.Dir(path), err)
	}
}
