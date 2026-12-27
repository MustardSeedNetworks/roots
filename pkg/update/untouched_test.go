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

// The update is cut off before it installs anything. The service runs on and saves, and
// when the update is settled later it does not come up until its package is put on again.
// The copy of the data in the update's folder is the older one by then.
func TestDataSavedAfterACutBeforeTheInstallationStays(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, mark string){
		"the mark is there": func(*testing.T, string) {},
		"it is empty":       func(t *testing.T, mark string) { t.Helper(); damage(t, mark, "empty") },
	} {
		t.Run(name, func(t *testing.T) {
			f := beforeUpdate(t)
			cutWithoutService(t, f)
			spoil(t, filepath.Join(f.attemptDir(t), "untouched.json"))
			writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved since")
			settle(t, f)
			if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v0.28.0 saved since" {
				t.Errorf("there is %q", got)
			}
		})
	}
}

// An attempt of a release that made no mark is settled as before: it may have been
// installed, so the copy goes back.
func TestAnAttemptWithoutTheMarkIsUndone(t *testing.T) {
	f := beforeUpdate(t)
	cutWithoutService(t, f)
	removeMark(t, f)
	writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved since")
	settle(t, f)
	if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v0.28.0 results" {
		t.Errorf("there is %q", got)
	}
}

// Whatever the installed program answers, and whether the service comes up or not, the copy
// from before the update does not go back.
func TestTheMarkAloneKeepsTheData(t *testing.T) {
	answers := map[string]func() (string, error){
		"the release from before": func() (string, error) { return "0.28.0", nil },
		"another one":             func() (string, error) { return "0.28.5", nil },
		"no version":              func() (string, error) { return "", errors.New("it does not run") },
	}
	services := map[string]func(*fixture) bool{
		"up":                       func(*fixture) bool { return true },
		"not up":                   func(*fixture) bool { return false },
		"up with the package anew": func(f *fixture) bool { return slices.Contains(f.method.calls, "reapply v0.28.0") },
	}
	for answer, ask := range answers {
		for service, up := range services {
			t.Run(answer+", "+service, func(t *testing.T) {
				f := beforeUpdate(t)
				cutWithoutService(t, f)
				f.healthy = func(string) bool { return up(f) }
				update.SetInstalled(f.updater, ask)
				writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved since")
				_, err := f.updater.Run(t.Context())
				if got := f.read(t, "widget.db"); got != "saved since" {
					t.Errorf("widget.db = %q; Run = %v", got, err)
				}
				another, reapplied := answer == "another one", slices.Contains(f.method.calls, "reapply v0.28.0")
				if reapplied == another || errors.Is(err, update.ErrSuperseded) != another {
					t.Errorf("Run = %v, and it did %v", err, f.method.calls)
				}
				if open := service == "not up" && !another; f.unfinished() != open {
					t.Errorf("unfinished = %v, want %v; Run = %v", f.unfinished(), open, err)
				}
			})
		}
	}
}

// By then another release can have been installed. It and its data stay, whether it comes up
// or not, and the attempt is gone.
func TestAReleaseInstalledAfterACutBeforeTheInstallationStays(t *testing.T) {
	for _, version := range []string{"0.27.0", "0.29.0", "0.30.0"} {
		t.Run(version, func(t *testing.T) {
			f := beforeUpdate(t)
			cutWithoutService(t, f)
			f.installByHand(t, version, "saved since")
			f.healthy = func(string) bool { return false }
			_, err := f.updater.Run(t.Context())
			if !errors.Is(err, update.ErrSuperseded) || f.unfinished() {
				t.Errorf("Run = %v, unfinished = %v", err, f.unfinished())
			}
			if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v"+version+" saved since" {
				t.Errorf("there is %q", got)
			}
		})
	}
}

// The mark goes before the first change to the installation, and the way back has none.
func TestTheMarkIsGoneBeforeTheInstallation(t *testing.T) {
	f := beforeUpdate(t)
	seen := false
	update.SetAfterStep(f.updater, func() {
		marks, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-*", "untouched.json"))
		if err != nil {
			t.Fatal(err)
		}
		seen = seen || len(marks) > 0
		if len(marks) > 0 && slices.ContainsFunc(f.method.calls, func(call string) bool { return strings.HasPrefix(call, "apply") }) {
			t.Errorf("%v is there after %v", marks, f.method.calls)
		}
	})
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !seen {
		t.Error("no step was seen with the mark")
	}
	if left := names(t, rollbackDir(f)); strings.Contains(left, "untouched.json") {
		t.Errorf("the way back holds %s", left)
	}
}

// removeMark makes the attempt one that may have installed something.
func removeMark(t *testing.T, f *fixture) {
	t.Helper()
	if err := os.Remove(filepath.Join(f.attemptDir(t), "untouched.json")); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	all := ""
	for _, entry := range entries {
		all += entry.Name() + " "
	}
	return all
}
