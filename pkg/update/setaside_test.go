// SPDX-License-Identifier: BUSL-1.1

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

// madeBy0761 makes the attempt look as 0.76.1 leaves it.
func madeBy0761(t *testing.T, f *fixture) {
	t.Helper()
	dir := f.attemptDir(t)
	if err := os.Remove(filepath.Join(dir, "reinstalled.json")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "restored.json"), "{}\n")
}

// Once an update is undone the copy never replaces the data again, whatever an
// administrator installs then. If that comes up the attempt is over. If not, it
// stays open, with the copy, for the administrator.
func TestAnUndoneUpdateNeverReplacesTheDataAgain(t *testing.T) {
	for _, version := range []string{"0.27.0", "0.28.0", "0.29.0", "0.30.0", "dev"} {
		for _, healthy := range []bool{true, false} {
			for _, old := range []bool{true, false} {
				name := version
				if !healthy {
					name += " does not come up"
				}
				if old {
					name += ", undone by 0.76.1"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					f := undoneUnseen(t)
					if old {
						madeBy0761(t, f)
					}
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
					if left := f.leftovers(t); healthy && len(left) != 0 {
						t.Errorf("left behind %v", left)
					}
					if point, found, err := update.LoadRollbackPoint(f.dataDir); healthy && (found || err != nil) {
						t.Errorf("a rollback to the old copy is offered: %+v, %v", point, err)
					}
				})
			}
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

// The power can fail while the replaced data is set aside. It is there after the
// next run, and there is never more than the newest.
func TestReplacedDataIsSetAsideOnce(t *testing.T) {
	for steps := 1; ; steps++ {
		f := failingUpdate(t)
		older := filepath.Join(filepath.Dir(f.dataDir), replacedData)
		if err := errors.Join(update.MakePrivateDir(older, f.updater.DataDirTrust), os.Mkdir(filepath.Join(older, "data"), 0o700)); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(older, "data", "widget.db"), "from an earlier update")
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
		if cut {
			f.updater.Running = afterCut(f, "0.28.0")
			f.updater.Source = fakeSource{latest: "v" + f.updater.Running}
			_, _ = f.updater.Run(t.Context())
		}
		want := "saved by 0.29.0"
		if !slices.Contains(f.method.calls, "apply v0.29.0") {
			want = "from an earlier update"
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

// A folder of an update by a release before 0.76.0 has no mark. Nothing settles it
// and nothing removes it: it may hold a copy somebody wants.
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
