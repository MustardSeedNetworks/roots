// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// damages are what a power cut, or somebody else, can make of a file.
var damages = map[string]func(whole []byte) []byte{
	"missing": nil,
	"empty":   func([]byte) []byte { return nil },
	"half":    func(whole []byte) []byte { return whole[:len(whole)/2] },
	"zeros":   func(whole []byte) []byte { return make([]byte, len(whole)) },
}

func damage(t *testing.T, path, how string) {
	t.Helper()
	if strings.HasSuffix(path, "held-room") && how != "missing" { // large, and nothing but zeros
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Truncate(path, map[string]int64{"half": info.Size() / 2, "zeros": info.Size()}[how]); err != nil {
			t.Fatal(err)
		}
		return
	}
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if damages[how] == nil {
		err = os.Remove(path)
	} else {
		err = os.WriteFile(path, damages[how](whole), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

const ofTheNewRelease = "of the new release"

// recorded is an update to v0.29.0, which changes the data as it starts.
func recorded(t *testing.T, comesUp func(version string) bool) *fixture {
	t.Helper()
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.healthy = func(version string) bool {
		if f.down() {
			return false
		}
		if version == "0.29.0" {
			writeFile(t, filepath.Join(f.dataDir, "widget.db"), ofTheNewRelease)
		}
		return comesUp(version)
	}
	if err := update.SaveSettings(f.dataDir, update.Settings{Mode: update.ModeCheck}); err != nil {
		t.Fatal(err)
	}
	return f
}

// recordedRollback is a rollback of it that was asked for.
func recordedRollback(t *testing.T, comesUp func(version string) bool) *fixture {
	t.Helper()
	f := recorded(t, func(string) bool { return true })
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.updater.Running = "0.29.0"
	inner := f.healthy
	f.healthy = func(version string) bool { return inner(version) && comesUp(version) }
	requestRollback(t, f.dataDir)
	return f
}

var courses = map[string]func(t *testing.T) *fixture{
	"update":   func(t *testing.T) *fixture { return recorded(t, func(string) bool { return true }) },
	"undone":   func(t *testing.T) *fixture { return recorded(t, func(v string) bool { return v != "0.29.0" }) },
	"rollback": func(t *testing.T) *fixture { return recordedRollback(t, func(string) bool { return true }) },
	"one by one": func(t *testing.T) *fixture {
		f := recorded(t, func(v string) bool { return v != "0.29.0" })
		update.SetOneByOne(f.updater)
		return f
	},
	"failed rollback": func(t *testing.T) *fixture {
		return recordedRollback(t, func(v string) bool { return v != "0.28.0" })
	},
}

// cutAfter cuts the run off at its step stop, and reports whether it got that far.
func (f *fixture) cutAfter(t *testing.T, stop int) bool {
	t.Helper()
	steps := 0
	f.updater.AfterStep = func() {
		if steps++; steps == stop {
			panic(powerCut{})
		}
	}
	cut := cutOff(func() { _, _ = f.updater.Run(t.Context()) })
	f.updater.AfterStep = nil
	return cut
}

// records are the updater's own files, by a name that is the same in every run.
func (f *fixture) records(t *testing.T) map[string]string {
	t.Helper()
	place, found := filepath.Dir(f.dataDir), map[string]string{}
	err := filepath.WalkDir(place, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(place, path)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		name := parts[len(parts)-1]
		if parts[0] == filepath.Base(f.dataDir) && !strings.HasPrefix(name, "update") {
			return nil
		}
		if name == "widget.db" || name == "current.db" || name == "installed" || strings.HasSuffix(name, ".deb") || name == "lock" || name == "run.lock" {
			return nil
		}
		if strings.HasPrefix(parts[0], ".widget-update-") && len(parts[0]) > 35 {
			parts[0] = "work"
		}
		found[strings.Join(parts, "/")] = path
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// ended says what a run left: the release that is on, and what is wrong with it.
func (f *fixture) ended(t *testing.T, err error) (release, wrong string) {
	t.Helper()
	release = strings.TrimPrefix(f.read(t, "installed"), "v")
	db := f.read(t, "widget.db")
	if want := map[string]string{"0.28.0": "results", "0.29.0": ofTheNewRelease}[release]; db != want {
		wrong += " data=" + db
	}
	if on := afterCut(f, f.updater.Running); on != release {
		wrong += " package=" + on
	}
	if update.CheckState(f.updater.Product, f.dataDir) != nil {
		wrong += " mixed"
	}
	if f.unfinished() {
		wrong += " unfinished"
	}
	if f.down() {
		wrong += " stopped"
	}
	if wrong != "" {
		e := "nil"
		if err != nil {
			e = strings.ReplaceAll(err.Error(), filepath.Dir(f.dataDir), "")
		}
		wrong += " {" + e + "}"
	}
	return release, wrong
}

// down reports a service that was stopped and not started since.
func (f *fixture) down() bool {
	for _, call := range slices.Backward(f.method.calls) {
		if call == "stop" || call == "start" {
			return call == "stop"
		}
	}
	return false
}

func (f *fixture) again(t *testing.T) (string, string) {
	t.Helper()
	f.updater.Running = afterCut(f, f.updater.Running)
	var log bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&log, nil))
	_, err := f.updater.Run(t.Context())
	release, wrong := f.ended(t, err)
	for _, event := range []string{"record_lost", "leftover_kept", "superseded"} {
		if strings.Contains(log.String(), "event=update."+event) {
			release += "+" + event
		}
	}
	return release, wrong
}

func TestExplore(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the table is the same everywhere")
	}
	outcomes := map[string][]int{}
	var mu sync.Mutex
	add := func(key string, stop int) { mu.Lock(); outcomes[key] = append(outcomes[key], stop); mu.Unlock() }
	t.Run("all", func(t *testing.T) {
		for course, begin := range courses {
			for stop := 1; ; stop++ {
				f := begin(t)
				if !f.cutAfter(t, stop) {
					add(course+" steps", stop-1)
					break
				}
				names := f.records(t)
				names["waiting request"] = ""
				reference, wrong := f.again(t)
				if wrong != "" {
					add(course+" REFERENCE "+wrong, stop)
				}
				for name := range names {
					for how := range damages {
						t.Run(fmt.Sprint(course, stop, name, how), func(t *testing.T) {
							t.Parallel()
							g := begin(t)
							g.cutAfter(t, stop)
							path := g.records(t)[name]
							if name == "waiting request" {
								if err := update.SaveRequest(g.dataDir, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest}); err != nil {
									t.Fatal(err)
								}
								path = filepath.Join(g.dataDir, "update-request.json")
							}
							damage(t, path, how)
							one, first := g.again(t)
							two, second := g.again(t)
							if first == "" && second == "" && one == reference && two == reference {
								add("fine", stop)
								return
							}
							add(fmt.Sprintf("%s | %s %s | want %s: %s%s || %s%s", course, name, how, reference, one, first, two, second), stop)
						})
					}
				}
			}
		}
	})
	for _, key := range slices.Sorted(maps.Keys(outcomes)) {
		if key == "fine" {
			t.Error(len(outcomes[key]), "fine")
			continue
		}
		slices.Sort(outcomes[key])
		t.Error(outcomes[key], key)
	}
	_ = errors.Is
}
