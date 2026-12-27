// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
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
	"stopped before": func(t *testing.T) *fixture {
		f := recorded(t, func(v string) bool { return v != "0.29.0" })
		f.method.down = true
		askForInstall(t, f, update.TriggerRequest)
		return f
	},
	"stopped before the rollback": func(t *testing.T) *fixture {
		f := recordedRollback(t, func(string) bool { return true })
		f.method.down = true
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
	if f.down() && !f.method.down {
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

	before := len(f.method.calls)
	err := f.again(t)
	needsRecord := slices.Contains(left, otherPackage)
	if needsRecord && f.method.down {
		// The run that was cut off may have started it, to see whether the release works.
		if !f.down() && slices.Contains(f.method.calls[before:], "start") {
			t.Errorf("the service that was stopped before is started: %v", err)
		}
		return
	}
	if needsRecord && f.down() {
		if !perhaps || !strings.Contains(err.Error(), "It cannot be told whether the data are complete") {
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

// Behind a link the folder is on record too. If that cannot be read, the data may be another
// folder's, so the run touches nothing. The reason holds the line that repairs the file, and
// with it the run goes on.
func TestADamagedRecordBehindALink(t *testing.T) {
	for course, begin := range courses {
		t.Run(course, func(t *testing.T) {
			t.Parallel()
			for stop := 1; ; stop++ {
				f := behind(begin(t))
				if !f.cutAfter(t, stop) {
					return
				}
				var where []string
				for name := range f.records(t) {
					if filepath.Base(name) == folderRecord {
						where = append(where, name)
					}
				}
				err := f.again(t)
				whole, wrong := f.ended(t)
				if len(wrong) > 0 {
					t.Errorf("step %d, nothing damaged: %s, %q: %v", stop, whole, wrong, err)
				}
				for _, name := range where {
					for _, how := range []string{"empty", "half", "zeros"} {
						t.Run(fmt.Sprintf("%d, %s %s", stop, name, how), func(t *testing.T) {
							f := behind(begin(t))
							f.cutAfter(t, stop)
							f.settlesOnceRepaired(t, f.records(t)[name], how, whole)
						})
					}
				}
			}
		})
	}
}

func (f *fixture) settlesOnceRepaired(t *testing.T, path, how, whole string) {
	t.Helper()
	damage(t, path, how)
	before := len(f.method.calls)
	err := f.again(t)
	if err != nil && strings.Contains(err.Error(), path) {
		if calls := f.method.calls[before:]; len(calls) > 0 {
			t.Errorf("%v, and yet it did %v", err, calls)
		}
		if errors.Is(err, update.ErrRollbackRefused) { // it had not begun
			whole = "0.29.0"
		} else if !f.unfinished() {
			t.Errorf("%v, and it does not count as unfinished", err)
		}
		_, line, _ := strings.Cut(err.Error(), "\n")
		writeFile(t, path, line)
		err = f.again(t)
	}
	if release, wrong := f.ended(t); release != whole || len(wrong) > 0 {
		t.Errorf("%s is left and not %s, %q: %v", release, whole, wrong, err)
	}
}

// workFolder is the folder of the run that was cut off.
func (f *fixture) workFolder(t *testing.T) string {
	t.Helper()
	found := f.workFolders(t)
	if len(found) != 1 {
		t.Fatalf("folders = %v, want one", found)
	}
	return filepath.Dir(found[0])
}

// With whole data the message names a folder that may go. The next update goes on.
func TestAfterALostRecordTheNextUpdateWorks(t *testing.T) {
	f := courses["update"](t)
	cutWhen(t, f, func() bool { return f.hasStateCopy(t) })
	folder := f.workFolder(t)
	damage(t, filepath.Join(folder, "attempt.json"), "empty")
	if err := f.again(t); err == nil || !strings.Contains(err.Error(), folder) || f.down() {
		t.Fatalf("Run = %v and down = %v, want the folder named and the service up", err, f.down())
	}
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if err := f.again(t); err != nil {
		t.Errorf("the next update = %v", err)
	}
	if release, wrong := f.ended(t); release != "0.29.0" || len(wrong) > 0 {
		t.Errorf("%s is on: %q", release, wrong)
	}
	if left := f.workFolders(t); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func (f *fixture) workFolders(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "state"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func (f *fixture) hasStateCopy(t *testing.T) bool {
	t.Helper()
	return len(f.workFolders(t)) == 1
}

// The run that was cut off had taken the new release's mark, and that release would not
// serve with it.
func TestAfterALostRecordTheServiceMayServe(t *testing.T) {
	f := courses["undone"](t)
	cutWhen(t, f, func() bool { return slices.Contains(f.marks(t), undoingFile) })
	damage(t, filepath.Join(f.workFolder(t), "attempt.json"), "empty")
	f.updater.Running = afterCut(f, "0.28.0")
	starts := 0
	f.updater.Method = onStart{f.method, func() error {
		starts++
		if err := errors.Join(update.CheckState(f.updater.Product, f.dataDir), f.answer()); err != nil {
			t.Errorf("the service is started and may not serve: %v", err)
		}
		return nil
	}}
	if _, err := f.updater.Run(t.Context()); err == nil || starts != 1 {
		t.Errorf("Run = %v after %d starts, want the reason after one", err, starts)
	}
}

// An update that was cut off in its download had not stopped the service. If it is down,
// somebody else has stopped it.
func TestALostRecordOfADownloadStartsNothing(t *testing.T) {
	f := courses["update"](t)
	var folders []string
	cutWhen(t, f, func() bool {
		var err error
		folders, err = filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "disposable.json"))
		return err == nil && len(folders) == 1
	})
	folder, err := filepath.EvalSymlinks(filepath.Dir(folders[0])) // macOS: /var is a link
	if err != nil {
		t.Fatal(err)
	}
	damage(t, folders[0], "empty")
	f.healthy = func(string) bool { return false }
	f.method.down, f.method.calls = true, nil
	f.updater.Source = fakeSource{latest: "v0.28.0"}
	var logged strings.Builder
	f.updater.Log = slog.New(slog.NewTextHandler(&logged, nil))
	if err = f.again(t); !errors.Is(err, update.ErrNotNewer) || slices.Contains(f.method.calls, "start") {
		t.Errorf("Run = %v with %v, want nothing to do and nothing started", err, f.method.calls)
	}
	if !strings.Contains(logged.String(), "folder="+folder) {
		t.Errorf("the folder is not named:\n%s", &logged)
	}
}

// Another run can end what this one saw before it had the lock.
func TestARecordThatIsGoneUnderTheLockIsNotLost(t *testing.T) {
	f := courses["update"](t)
	cutWhen(t, f, func() bool { return f.hasStateCopy(t) })
	folder := f.workFolder(t)
	damage(t, filepath.Join(folder, "attempt.json"), "empty")
	inner := f.healthy
	f.healthy = func(version string) bool {
		up := inner(version)
		if err := os.RemoveAll(folder); err != nil { // the first look has been taken
			t.Error(err)
		}
		return up
	}
	if err := f.again(t); err != nil {
		t.Errorf("Run = %v, want the update", err)
	}
	if release, wrong := f.ended(t); release != "0.29.0" || len(wrong) > 0 {
		t.Errorf("%s is on: %q", release, wrong)
	}
}

// Where the data may be of two versions the message says how to go on, and that works.
func TestTheWayOutOfDataOfTwoVersions(t *testing.T) {
	f := courses["one by one"](t)
	cutWhen(t, f, func() bool {
		mixed, _ := f.unclear(t)
		_, err := os.Lstat(filepath.Join(f.dataDir, "widget.db"))
		return mixed && err != nil
	})
	folder := f.workFolder(t)
	damage(t, filepath.Join(folder, "attempt.json"), "empty")
	err := f.again(t)
	if err == nil || !f.down() || !strings.Contains(err.Error(), `"state"`) || !strings.Contains(err.Error(), folder+"\n") {
		t.Fatalf("Run = %v and down = %v, want the service down and the way out", err, f.down())
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err = errors.Join(
		os.RemoveAll(f.dataDir),
		os.CopyFS(f.dataDir, os.DirFS(filepath.Join(folder, "state"))),
		os.Rename(folder, elsewhere),
	); err != nil {
		t.Fatal(err)
	}
	if err = f.again(t); !errors.Is(err, update.ErrNotNewer) {
		t.Errorf("Run = %v, want nothing to do", err)
	}
	if err = update.CheckState(f.updater.Product, f.dataDir); err != nil || f.unfinished() || len(f.marks(t)) > 0 {
		t.Errorf("CheckState = %v, unfinished = %v, marks = %v: the service would not start", err, f.unfinished(), f.marks(t))
	}
	if got := f.read(t, "widget.db"); got != "results" {
		t.Errorf("widget.db = %q", got)
	}
}

// The newer data can be back already, and the older release cannot work with them.
func TestAReleaseIsNotStartedOnDataOfWhichNobodyKnows(t *testing.T) {
	f := courses["failed rollback"](t)
	live := filepath.Join(f.dataDir, "update-live.json")
	cutWhen(t, f, func() bool {
		raw, _ := os.ReadFile(live) // there is none before the rollback
		return strings.Contains(string(raw), "newer")
	})
	damage(t, live, "empty")
	f.method.calls, f.method.failStop = append(f.method.calls, "cut"), f.method.stops+1
	err := f.again(t)
	if err == nil || !strings.Contains(err.Error(), "stop the service") {
		t.Fatalf("Run = %v, want the way back to the newer release refused", err)
	}
	if after := f.method.calls[slices.Index(f.method.calls, "cut"):]; slices.Contains(after, "start") {
		t.Errorf("calls = %v, want nothing started", after)
	}
}

func TestARefusedRollbackStartsNothingOnMixedData(t *testing.T) {
	for name, refuse := range map[string]func(f *fixture){
		"both packages are gone": func(f *fixture) {
			dir := rollbackDir(f)
			if err := errors.Join(os.RemoveAll(filepath.Join(dir, "previous")), os.RemoveAll(filepath.Join(dir, "next"))); err != nil {
				t.Error(err)
			}
			f.updater.Method = struct{ update.Method }{f.method} // nobody can tell what is installed
		},
		"the service does not stop": func(f *fixture) { f.method.failStop = f.method.stops + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			f := recordedRollback(t, func(string) bool { return true })
			update.SetOneByOne(f.updater)
			cutWhen(t, f, func() bool {
				mixed, _ := f.unclear(t)
				return mixed
			})
			f.method.calls = append(f.method.calls, "cut")
			refuse(f)
			err := f.again(t)
			if mixed, _ := f.unclear(t); err == nil || !mixed {
				t.Fatalf("Run = %v, mixed = %v; want the rollback refused", err, mixed)
			}
			if after := f.method.calls[slices.Index(f.method.calls, "cut"):]; slices.Contains(after, "start") {
				t.Errorf("calls = %v, want nothing started", after)
			}
		})
	}
}
