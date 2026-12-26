// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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
func (f *fixture) ended(t *testing.T) (release string, wrong []string) {
	t.Helper()
	release = strings.TrimPrefix(f.read(t, "installed"), "v")
	db := f.read(t, "widget.db")
	if want := map[string]string{"0.28.0": "results", "0.29.0": ofTheNewRelease}[release]; db != want {
		wrong = append(wrong, "data="+db)
	}
	if afterCut(f, f.updater.Running) != release {
		wrong = append(wrong, otherPackage)
	}
	if update.CheckState(f.updater.Product, f.dataDir) != nil {
		wrong = append(wrong, "shut out")
	}
	if f.unfinished() {
		wrong = append(wrong, "unfinished")
	}
	if f.down() {
		wrong = append(wrong, "stopped")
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

func (f *fixture) again(t *testing.T) error {
	t.Helper()
	f.updater.Running = afterCut(f, f.updater.Running)
	_, err := f.updater.Run(t.Context())
	return err
}

// otherPackage is data that the installed release did not write. If it is the later one, it
// brings them up to date as it starts.
const otherPackage = "the data are of another release than the package"

// refusals are the files without which a run that was cut off is not finished as asked, and
// what may then be left besides.
var refusals = map[string][]string{
	// What was going on, and from and to which release, is in no other place that only the
	// updater can write.
	"attempt.json": {otherPackage},
	"point.json":   {otherPackage},
	// That a rollback was asked for, and had stopped the service, is in no other place
	// before it has replaced something.
	"asked.json": {"stopped"},
	// The rollback has ended. What this holds back is an automatic update.
	"hold.json": nil,
	// It says itself that it cannot be read.
	"waiting request": nil,
}

// unclear reports whether the data may be of two versions, or be of a later release than
// the package, going by everything but the record.
func (f *fixture) unclear(t *testing.T) (mixed, perhaps bool) {
	t.Helper()
	_, err := os.Lstat(filepath.Join(f.dataDir, "update-mixed.json"))
	moving, globErr := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-*", "*.replaced"))
	if globErr != nil {
		t.Fatal(globErr)
	}
	live, _ := os.ReadFile(filepath.Join(f.dataDir, "update-live.json")) // there is none without an undoing
	return err == nil, err == nil || len(moving) > 0 || strings.Contains(string(live), "newer")
}

// A run is cut off after each of its steps, and then one of the updater's files is missing,
// empty, cut in half or all zeros. The next run and the one after it end as they do with
// whole files, or in one of the refusals above, and one release runs on whole data. Only
// where the data may not be whole does the service stay down without the record, and the
// answer says so.
//
// A power cut leaves no such file, since each is flushed: this is for a failing disk, and
// for somebody's hand. CI runs all of it in Update Cut Off.
func TestDamagedRecords(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("what the updater makes of a file does not depend on the system")
	}
	hows := []string{"empty"}
	if os.Getenv("UPDATE_TEST_ALL_DAMAGES") != "" {
		hows = slices.Sorted(maps.Keys(damages))
	}
	for course, begin := range courses {
		t.Run(course, func(t *testing.T) {
			for stop := 1; ; stop++ {
				f := begin(t)
				if !f.cutAfter(t, stop) {
					return
				}
				names := f.records(t)
				names[waitingRequest] = ""
				err := f.again(t)
				whole, wrong := f.ended(t)
				if len(wrong) > 0 {
					t.Errorf("step %d, nothing damaged: %s, %q: %v", stop, whole, wrong, err)
				}
				for name := range names {
					for _, how := range hows {
						t.Run(fmt.Sprintf("%d, %s %s", stop, name, how), func(t *testing.T) {
							t.Parallel()
							f := begin(t)
							f.cutAfter(t, stop)
							f.settlesWithout(t, name, how, whole)
						})
					}
				}
			}
		})
	}
}

const waitingRequest = "waiting request"

func (f *fixture) settlesWithout(t *testing.T, name, how, whole string) {
	t.Helper()
	path := f.records(t)[name]
	if name == waitingRequest {
		request := update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest}
		if err := update.SaveRequest(f.dataDir, request); err != nil {
			t.Fatal(err)
		}
		path = filepath.Join(f.dataDir, "update-request.json")
	}
	damage(t, path, how)
	mixed, perhaps := f.unclear(t)
	left, refused := refusals[filepath.Base(name)]

	err := f.again(t)
	needsRecord := slices.Contains(left, otherPackage)
	if needsRecord && f.down() {
		if !perhaps || !strings.Contains(err.Error(), "cannot be told, so the service stays stopped") {
			t.Errorf("the service stays down on data that are whole, or without a word: %v", err)
		}
		return
	}
	if needsRecord && mixed {
		t.Fatalf("the service runs on data of two versions: %v", err)
	}
	release, wrong := f.ended(t)
	if release != whole && !refused {
		t.Errorf("the next run leaves %s and not %s: %v", release, whole, err)
	}
	laterErr := f.again(t)
	_, later := f.ended(t)
	for _, what := range append(wrong, later...) {
		if !slices.Contains(left, what) {
			t.Errorf("%s: %v; then %v", what, err, laterErr)
		}
	}
}
