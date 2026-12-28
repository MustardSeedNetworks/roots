// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// keptPackages are the packages that an unfinished update or rollback of f is finished with.
func keptPackages(t *testing.T, f *fixture) []string {
	t.Helper()
	packages, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-*", "*", "widget_*.deb"))
	if err != nil {
		t.Fatal(err)
	}
	return packages
}

// eachCut cuts what start begins off after every step, and calls then where that left it
// unfinished.
func eachCut(t *testing.T, start func(*testing.T) *fixture, then func(t *testing.T, f *fixture)) (cuts int) {
	t.Helper()
	for steps := 1; ; steps++ {
		f, count := start(t), 0
		m := steppedMethod{fakeMethod: f.method}
		m.step = func() {
			if count++; count == steps {
				panic(powerCut{})
			}
		}
		f.updater.Method = m
		if !cutAt(t, f.updater, m.step) {
			return cuts
		}
		f.updater.Method = f.method
		// A folder in which nothing is unfinished but the way back needs no package.
		dirs, _ := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-*", "keeping.json"))
		if !f.unfinished() || len(dirs) > 0 {
			continue
		}
		cuts++
		then(t, f)
		if t.Failed() {
			t.Fatalf("cut after step %d; calls %v", steps, f.method.calls)
		}
	}
}

// oneByOne is start where the data are swapped entry by entry, as always on Windows.
func oneByOne(start func(*testing.T) *fixture) func(*testing.T) *fixture {
	return func(t *testing.T) *fixture {
		t.Helper()
		f := start(t)
		update.SetOneByOne(f.updater)
		return f
	}
}

func (f *fixture) byHand(t *testing.T, version string) {
	t.Helper()
	writeFile(t, filepath.Join(f.dataDir, "installed"), "v"+version)
	f.method.halfInstalled, f.method.record = false, "v"+version
	f.updater.Running = version
	f.method.calls = nil
}

// The packages that an update or a rollback was cut off with can be gone or damaged. That
// must not keep every later release away once a whole release is installed.
func TestWhatWasCutShortEndsWithoutItsPackages(t *testing.T) {
	sameOnWindows(t)
	for name, start := range map[string]func(*testing.T) *fixture{
		"update": beforeUpdate, "update that fails": failingUpdate,
		"rollback": askedToRollBack, "rollback that fails": failingRollback,
	} {
		for _, installed := range []string{"0.28.0", "0.29.0", "0.30.0"} {
			t.Run(name+", "+installed, func(t *testing.T) {
				t.Parallel()
				mixed := 0
				cuts := eachCut(t, start, func(t *testing.T, f *fixture) {
					if update.CheckState(f.updater.Product, f.dataDir) != nil {
						mixed++
						if installed == "0.29.0" {
							return // see TestUnfinishedWithoutItsPackagesSaysTheWayOut
						}
					}
					f.byHand(t, installed)
					f.healthy = func(string) bool { return update.CheckState(f.updater.Product, f.dataDir) == nil }
					for _, path := range keptPackages(t, f) {
						if err := os.Remove(path); err != nil {
							t.Fatal(err)
						}
					}
					_, err := f.updater.Run(t.Context())
					if f.unfinished() {
						t.Fatalf("it is still unfinished: %v", err)
					}
					if installed != "0.30.0" && err != nil && strings.Contains(err.Error(), "still running") &&
						!strings.Contains(err.Error(), "checked and not repaired") {
						t.Errorf("Run = %v, which does not say that nothing was repaired", err)
					}
					if got := f.read(t, "installed"); got != "v"+installed {
						t.Errorf("%s is installed now", got)
					}
					if err = update.CheckState(f.updater.Product, f.dataDir); err != nil {
						t.Error(err)
					}
					f.updater.Running, f.updater.Source = installed, fakeSource{latest: "v0.31.0"}
					if got, err := f.updater.Run(t.Context()); err != nil || got != "0.31.0" {
						t.Errorf("the next update: %q, %v", got, err)
					}
				})
				t.Logf("%d cuts, %d of them with data of two versions", cuts, mixed)
				if cuts < 5 {
					t.Fatal("the test is not cutting where it thinks")
				}
			})
		}
	}
}

// codes are what the status of an attempt that ended with err says to a page.
func codes(err error) string {
	var codes []string
	for _, text := range update.StatusFor(time.Now(), "0.28.0", "", err).Texts {
		codes = append(codes, text.Code)
	}
	return strings.Join(codes, " ")
}

// An installation that is not complete, or not known to be, ends nothing. The text says
// what to install.
func TestUnfinishedWithoutItsPackagesSaysTheWayOut(t *testing.T) {
	sameOnWindows(t)
	for name, start := range map[string]func(*testing.T) *fixture{
		"update that fails": failingUpdate, "rollback": askedToRollBack,
		"update that fails, one by one": oneByOne(failingUpdate), "rollback, one by one": oneByOne(askedToRollBack),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eachCut(t, start, func(t *testing.T, f *fixture) {
				for _, path := range keptPackages(t, f) {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
				f.byHand(t, "0.28.0")
				f.method.halfInstalled = true
				f.healthy = func(string) bool { return update.CheckState(f.updater.Product, f.dataDir) == nil }
				database := func() string { // it is missing while the data are swapped one by one
					body, err := os.ReadFile(filepath.Join(f.dataDir, "widget.db"))
					return fmt.Sprintf("%q, missing: %v", body, errors.Is(err, fs.ErrNotExist))
				}
				before := database()
				_, err := f.updater.Run(t.Context())
				if !f.unfinished() {
					return // one that had changed nothing yet, and needs no package
				}
				for _, want := range []string{"is gone", "it is half installed", "Install 0.28.0", "later than 0.29.0", "by hand"} {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("Run = %v, want %q in it", err, want)
					}
				}
				if got := codes(err); !strings.HasPrefix(got, "cut_short kept_gone not_whole install_by_hand") {
					t.Errorf("Run = %v, with the codes %q", err, got)
				}
				if after := database(); after != before {
					t.Errorf("widget.db = %s, was %s", after, before)
				}
			})
		})
	}
}

// slowToTell is a package manager whose answer is asked for as the test wants.
type slowToTell struct {
	*fakeMethod

	asked func(times int) error
	times *int
}

func (m slowToTell) Whole(ctx context.Context, version string) error {
	*m.times++
	if err := m.asked(*m.times); err != nil {
		return err
	}
	return m.fakeMethod.Whole(ctx, version)
}

// What is not known for sure changes nothing, and what changed after the first answer counts.
func TestTheInstallationIsAskedForAgainAtThePackageStep(t *testing.T) {
	broken := errors.New("the package manager does not answer")
	for name, tc := range map[string]struct {
		failFrom int
		stopped  bool
	}{"at once": {1, false}, "after the service was stopped": {2, true}} {
		t.Run(name, func(t *testing.T) {
			f := failingUpdate(t)
			if !cutAt(t, f.updater, f.onceBegun) {
				t.Fatal("not cut off")
			}
			for _, path := range keptPackages(t, f) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			f.byHand(t, "0.28.0")
			times := 0
			f.updater.Method = slowToTell{f.method, func(times int) error {
				if times >= tc.failFrom {
					return broken
				}
				return nil
			}, &times}
			_, err := f.updater.Run(t.Context())
			if !errors.Is(err, broken) || !f.unfinished() {
				t.Fatalf("Run = %v, unfinished %v", err, f.unfinished())
			}
			calls := strings.Join(f.method.calls, " ")
			if strings.Contains(calls, "stop") != tc.stopped || tc.stopped && !strings.HasSuffix(calls, "start") {
				t.Errorf("calls = %v", f.method.calls)
			}
			f.updater.Method = f.method
			if _, err = f.updater.Run(t.Context()); f.unfinished() {
				t.Errorf("the next run did not end it: %v", err)
			}
		})
	}
}

// Why the older release was only checked is not said of the newer one, whose package goes on.
func TestAnOutcomeSaysOfTheRightReleaseThatItWasChecked(t *testing.T) {
	f := askedToRollBack(t)
	cutWhen(t, f, func() bool {
		raw, _ := os.ReadFile(filepath.Join(f.dataDir, update.LiveName)) // there is none before
		return strings.Contains(string(raw), "older")
	})
	if err := os.RemoveAll(filepath.Join(rollbackDir(f), "previous")); err != nil {
		t.Fatal(err)
	}
	f.byHand(t, "0.28.0")
	times, broken := 0, errors.New("the package manager does not answer")
	f.updater.Method = slowToTell{f.method, func(times int) error {
		if times > 1 {
			return broken
		}
		return nil
	}, &times}
	_, err := f.updater.Run(t.Context())
	if !errors.Is(err, broken) || !strings.Contains(err.Error(), "failed and 0.29.0 was restored") || strings.Contains(err.Error(), "not repaired") {
		t.Errorf("Run = %v", err)
	}
	if f.unfinished() || f.method.record != "v0.29.0" {
		t.Errorf("unfinished = %v, and %s is installed", f.unfinished(), f.method.record)
	}
}

// The release that a rollback goes back to can fail when the package to undo it is gone.
func TestARollbackThatCanGoNowhereNamesBothReleases(t *testing.T) {
	f := askedToRollBack(t)
	cutWhen(t, f, func() bool {
		raw, _ := os.ReadFile(filepath.Join(f.dataDir, update.LiveName))
		return strings.Contains(string(raw), "older")
	})
	if err := os.RemoveAll(filepath.Join(rollbackDir(f), "next")); err != nil {
		t.Fatal(err)
	}
	f.byHand(t, "0.28.0")
	f.healthy = func(string) bool { return false }
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "0.29.0 cannot be restored either, because the kept package of 0.29.0 is gone") {
		t.Errorf("Run = %v", err)
	}
	if got := codes(err); !strings.HasSuffix(got, "kept_gone not_undone tried_again") || !f.unfinished() {
		t.Errorf("Run = %v, with the codes %q, unfinished %v", err, got, f.unfinished())
	}
}

// A package that is there and does not verify is told apart: somebody may have changed it.
func TestADamagedPackageIsNamedAsSuch(t *testing.T) {
	f := failingUpdate(t)
	if !cutAt(t, f.updater, f.onceBegun) {
		t.Fatal("not cut off")
	}
	for _, path := range keptPackages(t, f) {
		writeFile(t, path, "something else")
	}
	f.byHand(t, "0.28.0")
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "the kept package of 0.28.0 is damaged or was changed") || f.unfinished() {
		t.Fatalf("Run = %v, unfinished %v", err, f.unfinished())
	}
	if got := codes(err); !strings.HasSuffix(got, "kept_damaged not_repaired") {
		t.Errorf("Run = %v, with the codes %q", err, got)
	}
}

// A package manager can refuse every package before it changes anything. The release from
// before is then still there, and the service must not stay down for a package it does not
// need.
func TestARefusedPackageLeavesTheReleaseRunning(t *testing.T) {
	refused := errors.New("the package does not verify")
	for name, tc := range map[string]struct {
		start func(*testing.T) *fixture
		runs  string
	}{"update": {beforeUpdate, "0.28.0"}, "rollback": {askedToRollBack, "0.29.0"}} {
		t.Run(name, func(t *testing.T) {
			f := tc.start(t)
			before := f.read(t, "widget.db")
			f.method.calls, f.method.refuses = nil, refused
			_, err := f.updater.Run(t.Context())
			if !errors.Is(err, refused) || !strings.Contains(err.Error(), tc.runs+" is still running") {
				t.Errorf("Run = %v", err)
			}
			if got := codes(err); !strings.HasSuffix(got, "kept_refused not_repaired") {
				t.Errorf("Run = %v, with the codes %q", err, got)
			}
			if f.unfinished() {
				t.Error("it is unfinished, and every later run stops the service again")
			}
			if calls := strings.Join(f.method.calls, " "); !strings.HasSuffix(calls, "start") {
				t.Errorf("calls = %s", calls)
			}
			if got := f.read(t, "widget.db"); got != before || f.read(t, "installed") != "v"+tc.runs {
				t.Errorf("widget.db = %q, was %q; %s is installed", got, before, f.read(t, "installed"))
			}
		})
	}
}

// Windows Installer also counts as at work for a moment while its service starts or stops by
// itself. A question at just that moment leaves it unfinished, and the next run ends it.
func TestAnInstallerThatIsBusyOnceOnlyDelaysTheEnd(t *testing.T) {
	refused := errors.New("the package does not verify")
	for name, tc := range map[string]struct {
		start func(*testing.T) *fixture
		runs  string
	}{"update": {beforeUpdate, "0.28.0"}, "rollback": {askedToRollBack, "0.29.0"}} {
		t.Run(name, func(t *testing.T) {
			f := tc.start(t)
			before := f.read(t, "widget.db")
			f.method.calls, f.method.refuses = nil, refused
			asked := false
			defer update.Installing(func() bool {
				if asked || strings.Count(strings.Join(f.method.calls, " "), "refuse") < 2 {
					return false
				}
				asked = true // after the package to go back to
				return true
			})()
			if _, err := f.updater.Run(t.Context()); err == nil || !asked || !f.unfinished() {
				t.Fatalf("Run = %v, asked right after the package: %v, unfinished: %v", err, asked, f.unfinished())
			}
			_, err := f.updater.Run(t.Context())
			if f.unfinished() || !strings.HasSuffix(strings.Join(f.method.calls, " "), "start") {
				t.Errorf("the next run = %v, unfinished: %v; calls %v", err, f.unfinished(), f.method.calls)
			}
			if got := f.read(t, "widget.db"); got != before || f.read(t, "installed") != "v"+tc.runs {
				t.Errorf("widget.db = %q, was %q; %s is installed", got, before, f.read(t, "installed"))
			}
		})
	}
}

// The same for a run that goes on with what was cut short, whichever release is there by
// then. Only an installation that is not complete keeps it open.
func TestARefusedPackageEndsWhatWasCutShort(t *testing.T) {
	sameOnWindows(t)
	refused := errors.New("the package does not verify")
	for name, start := range map[string]func(*testing.T) *fixture{
		"update": beforeUpdate, "update that fails": failingUpdate,
		"rollback": askedToRollBack, "rollback that fails": failingRollback,
	} {
		for _, installed := range []string{"0.28.0", "0.29.0"} {
			for _, half := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, %s, half installed %v", name, installed, half), func(t *testing.T) {
					t.Parallel()
					open := 0
					cuts := eachCut(t, start, func(t *testing.T, f *fixture) {
						if update.CheckState(f.updater.Product, f.dataDir) != nil && installed == "0.29.0" {
							return // the package of the other release is needed for these data
						}
						f.byHand(t, installed)
						f.method.refuses, f.method.halfInstalled = refused, half
						f.healthy = func(string) bool { return update.CheckState(f.updater.Product, f.dataDir) == nil }
						_, err := f.updater.Run(t.Context())
						if f.unfinished() {
							open++
							if !half {
								t.Errorf("it is still unfinished: %v", err)
							}
						}
						if f.method.record != "v"+installed {
							t.Errorf("%s is installed now", f.method.record)
						}
					})
					if cuts < 5 || half && open == 0 {
						t.Fatalf("%d cuts, %d of them still open", cuts, open)
					}
				})
			}
		}
	}
}

// The run that ends it without a package can be cut off as well, before the release has come
// up or after its marks were written. The next one ends it then, and nothing is lost.
func TestEndingItWithoutThePackageCanBeCutOff(t *testing.T) {
	sameOnWindows(t)
	for name, tc := range map[string]struct {
		start func(*testing.T) *fixture
		// begun is a file that is there once the first run has begun what the second ends.
		begun, installed string
	}{
		"the update stays":       {beforeUpdate, ".widget-update-*/installing.json", "0.29.0"},
		"the update is undone":   {failingUpdate, ".widget-update-*/reinstalled.json", "0.28.0"},
		"the rollback is done":   {askedToRollBack, ".widget-rollback/previous-on.json", "0.28.0"},
		"the rollback is undone": {failingRollback, ".widget-rollback/next-on.json", "0.29.0"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ended := func(t *testing.T) *fixture {
				f := tc.start(t)
				cutWhen(t, f, func() bool {
					begun, _ := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), filepath.FromSlash(tc.begun)))
					return len(begun) > 0
				})
				f.byHand(t, tc.installed)
				f.healthy = func(string) bool { return update.CheckState(f.updater.Product, f.dataDir) == nil }
				for _, path := range keptPackages(t, f) {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
				return f
			}
			whole := ended(t)
			_, first := whole.updater.Run(t.Context())
			want := whole.read(t, "widget.db")
			cuts := eachCut(t, ended, func(t *testing.T, f *fixture) {
				_, err := f.updater.Run(t.Context())
				if f.unfinished() {
					t.Errorf("it is still unfinished: %v", err)
				}
				if got := f.read(t, "widget.db"); got != want || f.method.record != "v"+tc.installed {
					t.Errorf("widget.db = %q, want %q; %s is installed", got, want, f.method.record)
				}
				if last := f.method.calls[len(f.method.calls)-1]; last != "start" {
					t.Errorf("the service is left down: %v", f.method.calls)
				}
			})
			t.Logf("%d cuts; without one: %v", cuts, first)
			if cuts < 2 {
				t.Fatal("the test is not cutting where it thinks")
			}
		})
	}
}
