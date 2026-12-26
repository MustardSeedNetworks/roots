// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

const (
	unansweredFile = "update-unanswered.json"
	undoingFile    = "update-undoing.json"
	answeredFile   = "update-answered.json"
)

// marking is an update to v0.29.0.
func marking(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, "0.28.0", "v0.29.0")
	writeFile(t, filepath.Join(f.dataDir, "data"), strings.Repeat("x", 1<<20))
	return f
}

// markedAndCut is such an update that a power cut ended when the new release had changed
// the data and done what serving does. It is up no more after that.
func markedAndCut(t *testing.T, serving func(f *fixture)) *fixture {
	t.Helper()
	f := marking(t)
	f.healthy = func(string) bool {
		if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
			t.Error(err)
		}
		writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
		serving(f)
		panic(powerCut{})
	}
	if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
		t.Fatal("the new release was not started")
	}
	f.updater.Running = afterCut(f, "0.28.0")
	f.healthy = func(version string) bool { return version != "0.29.0" }
	return f
}

func notServing(*fixture) {}

// holderPatience is how long the updater waits in these tests for a process started by hand.
const holderPatience = 100 * time.Millisecond

func (f *fixture) answer() error {
	return f.updater.Product.Answering(f.dataDir)()
}

// noCopies is a disk on which no copy of the current data fits.
func (f *fixture) noCopies() {
	update.SetFault(f.updater, func(path string) error {
		if base := filepath.Base(path); base == "current" || strings.HasPrefix(base, "since-") {
			return noRoomLeft()
		}
		return nil
	})
}

func (f *fixture) marks(t *testing.T) (found []string) {
	t.Helper()
	for _, name := range []string{unansweredFile, undoingFile, answeredFile} {
		if _, err := os.Lstat(filepath.Join(f.dataDir, name)); err == nil {
			found = append(found, name)
		}
	}
	return found
}

// assertWentBack wants the older release and its data, or everything as the new one left it.
func (f *fixture) assertWentBack(t *testing.T, err error, back bool) {
	t.Helper()
	want := "of the new release"
	if back {
		want = "results"
	}
	if got := f.read(t, "widget.db"); got != want || errors.Is(err, update.ErrRolledBack) != back {
		t.Errorf("Run = %v and widget.db = %q, want %q", err, got, want)
	}
}

func TestTheMarkIsThereBeforeTheNewRelease(t *testing.T) {
	f := marking(t)
	f.healthy = func(string) bool {
		info, err := os.Lstat(filepath.Join(f.dataDir, unansweredFile))
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", info.Mode())
		}
		if err = f.answer(); err != nil {
			t.Errorf("Answering: %v", err)
		}
		if left := f.marks(t); len(left) != 0 {
			t.Errorf("left: %v", left)
		}
		if err = f.answer(); err != nil {
			t.Errorf("Answering once more: %v", err)
		}
		return true
	}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// After a cut only the mark counts.
func TestAfterACutTheMarkDecides(t *testing.T) {
	for name, test := range map[string]struct {
		serving func(t *testing.T, f *fixture)
		back    bool
	}{
		"it never served": {serving: func(*testing.T, *fixture) {}, back: true},
		"it served": {serving: func(t *testing.T, f *fixture) {
			if err := f.answer(); err != nil {
				t.Error(err)
			}
		}},
		"it served and refuses for room later": {serving: func(t *testing.T, f *fixture) {
			if err := f.answer(); err != nil {
				t.Error(err)
			}
			update.NextStart()
			startWith(t, f, tooMuch)
		}},
		"it had taken the mark and was cut off then": {serving: func(t *testing.T, f *fixture) {
			from, to := filepath.Join(f.dataDir, unansweredFile), filepath.Join(f.dataDir, answeredFile)
			if err := os.Rename(from, to); err != nil {
				t.Error(err)
			}
		}},
		"the mark is empty": {serving: func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.dataDir, unansweredFile), "")
		}},
		"the mark is another release's": {serving: func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.dataDir, unansweredFile), `{"version":"0.28.5"}`)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := markedAndCut(t, func(f *fixture) { test.serving(t, f) })
			f.noCopies()
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, test.back)
			if test.back && len(f.marks(t)) != 0 {
				t.Errorf("left: %v", f.marks(t))
			}
			if !test.back && update.CheckState(f.updater.Product, f.dataDir) != nil {
				t.Error("the release that keeps its data may not start")
			}
		})
	}
}

// A release that started before the updater took the mark gets to serve at any moment of
// the undoing. Either it serves and its data stay, or they go and it does not.
func TestServingAndUndoingAtTheSameTime(t *testing.T) {
	for name, move := range waysToMove {
		t.Run(name, func(t *testing.T) { servingAtEachStep(t, move) })
	}
}

// waysToMove are how older data go live. Windows only has the second.
var waysToMove = map[string]func(u *update.Updater){
	"in one step":        func(*update.Updater) {},
	"entry by entry":     update.SetOneByOne,
	"the one step fails": update.SetNoExchange,
}

func servingAtEachStep(t *testing.T, move func(u *update.Updater)) {
	served, refused := 0, 0
	for stop, done := 1, false; !done; stop++ {
		t.Run(strconv.Itoa(stop), func(t *testing.T) {
			f := markedAndCut(t, notServing)
			move(f.updater)
			f.noCopies()
			steps, answer := 0, error(nil)
			f.updater.AfterStep = func() {
				if steps++; steps == stop {
					answer = f.answer()
				}
			}
			_, err := f.updater.Run(t.Context())
			if done = steps < stop; done {
				answer = f.answer() // the late one: everything is over
			}
			f.assertWentBack(t, err, answer != nil)
			if answer != nil {
				refused++
			} else {
				served++
			}
		})
		if t.Failed() {
			return
		}
	}
	if served == 0 || refused < 2 {
		t.Errorf("%d served and %d refused, want both, and more than the last one refused", served, refused)
	}
}

// The undoing is cut off after each step, and the next run ends it.
func TestAnUndoingThatTookTheMarkSurvivesACut(t *testing.T) {
	for name, move := range waysToMove {
		t.Run(name, func(t *testing.T) { cutAtEachStep(t, move) })
	}
}

func cutAtEachStep(t *testing.T, move func(u *update.Updater)) {
	took := false
	for stop, done := 1, false; !done; stop++ {
		t.Run(strconv.Itoa(stop), func(t *testing.T) {
			f := markedAndCut(t, notServing)
			move(f.updater)
			f.noCopies()
			steps := 0
			f.updater.AfterStep = func() {
				if steps++; steps == stop {
					panic(powerCut{})
				}
			}
			done = !cutOff(func() { _, _ = f.updater.Run(t.Context()) })
			f.updater.AfterStep = nil
			if !done {
				if _, err := os.Lstat(filepath.Join(f.dataDir, undoingFile)); err == nil {
					took = true
					if update.CheckState(f.updater.Product, f.dataDir) == nil {
						t.Error("a release may start on data that are about to be replaced")
					}
				}
				f.updater.Running = afterCut(f, "0.28.0")
				if live, _ := os.ReadFile(filepath.Join(f.dataDir, "widget.db")); string(live) == "results" {
					update.SetFault(f.updater, nil) // the room that was held for the undoing is free by now
				}
				_, err := f.updater.Run(t.Context())
				if err != nil && !errors.Is(err, update.ErrRolledBack) && !errors.Is(err, update.ErrHeld) {
					t.Error(err)
				}
			}
			for name, want := range map[string]string{"installed": "v0.28.0", "widget.db": "results"} {
				if got := f.read(t, name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			if left := f.marks(t); len(left) != 0 {
				t.Errorf("left: %v", left)
			}
		})
		if t.Failed() {
			return
		}
	}
	if !took {
		t.Error("no cut came while the updater had the mark")
	}
}

// If nothing was replaced yet, a release that comes up after the cut keeps its data.
func TestTheMarkGoesBackToAReleaseThatComesUp(t *testing.T) {
	f := markedAndCut(t, notServing)
	f.noCopies()
	f.updater.AfterStep = func() {
		if _, err := os.Lstat(filepath.Join(f.dataDir, undoingFile)); err == nil {
			panic(powerCut{})
		}
	}
	if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
		t.Fatal("the updater did not take the mark")
	}
	f.updater.AfterStep = nil
	f.healthy = func(string) bool {
		if err := errors.Join(update.CheckState(f.updater.Product, f.dataDir), f.answer()); err != nil {
			t.Error(err)
		}
		return true
	}
	if _, err := f.updater.Run(t.Context()); err != nil && !errors.Is(err, update.ErrSuperseded) {
		t.Error(err)
	}
	if got := f.read(t, "widget.db"); got != "of the new release" {
		t.Errorf("widget.db = %q", got)
	}
}

// lockedOut is a service that cannot start while another process has the data.
type lockedOut struct {
	*fakeMethod
	dir string
}

func (m lockedOut) Start(ctx context.Context) error {
	if _, held, err := instance.Probe(m.dir); err != nil || held {
		return errors.Join(errors.New("the service does not start"), err)
	}
	return m.fakeMethod.Start(ctx)
}

// A copy made while somebody worked with the data can be half old and half new. It is what an
// undoing goes back to, so it is made once more.
func TestTheFirstCopyIsOfDataAtRest(t *testing.T) {
	for name, starts := range map[string]int{"nobody starts it": 0, "started and ended once": 1, "every time": 2} {
		t.Run(name, func(t *testing.T) {
			f := marking(t)
			f.healthy = func(version string) bool { return version != "0.29.0" }
			lock, err := instance.Acquire(f.updater.LockDir) // the service had run
			if err != nil {
				t.Fatal(err)
			}
			if err = lock.Release(); err != nil {
				t.Fatal(err)
			}
			var logged strings.Builder
			f.updater.Log = slog.New(slog.NewTextHandler(&logged, nil))
			done := -1 // the copies in which it was started
			update.SetCopied(f.updater, func() {
				again := strings.Count(logged.String(), "update.copied_in_use")
				if again == done || again >= starts {
					return
				}
				done = again
				byHand, acquireErr := instance.Acquire(f.updater.LockDir)
				if acquireErr != nil {
					t.Fatal(acquireErr)
				}
				writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved by hand")
				if err := byHand.Release(); err != nil {
					t.Fatal(err)
				}
			})
			update.SetHolderWait(f.updater, holderPatience)
			_, err = f.updater.Run(t.Context())
			if got := strings.Count(logged.String(), "update.copied_in_use"); got != starts {
				t.Errorf("%d copies were not used, want %d", got, starts)
			}
			want := map[int]string{0: "results", 1: "saved by hand", 2: "saved by hand"}[starts]
			if got := f.read(t, "widget.db"); got != want {
				t.Errorf("widget.db = %q, want %q", got, want)
			}
			st := update.StatusFor(time.Now(), "0.28.0", "", err)
			if refused := st.Cause == update.CauseInUse; refused != (starts == 2) {
				t.Errorf("Run = %v, want it refused: %v", err, starts == 2)
			}
			applied := slices.ContainsFunc(f.method.calls, func(call string) bool { return strings.HasPrefix(call, "apply") })
			if applied != (starts < 2) || f.read(t, "installed") != "v0.28.0" {
				t.Errorf("calls = %v", f.method.calls)
			}
			if last := f.method.calls[len(f.method.calls)-1]; last != "start" {
				t.Errorf("the last call is %q, want the service up", last)
			}
		})
	}
}

// While the process runs the service cannot start again. Once it has ended the next run
// starts it.
func TestTheRunAfterARefusedRollbackStartsTheService(t *testing.T) {
	f := updated(t)
	lock, err := instance.Acquire(f.updater.LockDir)
	if err != nil {
		t.Fatal(err)
	}
	f.updater.Method = lockedOut{f.method, f.updater.LockDir}
	requestRollback(t, f.dataDir)
	update.SetHolderWait(f.updater, holderPatience)
	if _, err = f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "the rollback did not begin") {
		t.Errorf("Run = %v, want the rollback refused", err)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	f.method.calls = nil
	if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrNotNewer) {
		t.Errorf("Run = %v, want nothing to do", err)
	}
	if !slices.Equal(f.method.calls, []string{"start"}) {
		t.Errorf("calls = %v, want the service started", f.method.calls)
	}
}

// The run that installed the release goes back also if it had begun to serve, and tells
// from when on changes are lost.
func TestTheSameRunTellsWhatIsLost(t *testing.T) {
	for name, serves := range map[string]bool{"it had begun to serve": true, "it had not": false} {
		t.Run(name, func(t *testing.T) {
			f := marking(t)
			f.noCopies()
			var logged strings.Builder
			f.updater.Log = slog.New(slog.NewTextHandler(&logged, nil))
			taken := false
			f.updater.AfterStep = func() {
				mark, err := os.Stat(filepath.Join(f.dataDir, undoingFile))
				if taken || err != nil {
					return
				}
				taken = mark.Size() > 0 // an empty one stands for none
				if last := f.method.calls[len(f.method.calls)-1]; last != "stop" {
					t.Errorf("the updater takes the data after %q, want the service stopped", last)
				}
			}
			answer := func() error { return nil }
			if serves {
				answer = f.answer
			}
			f.healthy = func(version string) bool {
				if version == "0.29.0" {
					writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
					if err := answer(); err != nil {
						t.Error(err)
					}
					answer = func() error { return nil }
				}
				return version != "0.29.0"
			}
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, true)
			if told := err != nil && strings.Contains(err.Error(), "what was saved since 20"); told != serves {
				t.Errorf("Run = %v, want it to tell of a loss: %v", err, serves)
			}
			if told := strings.Contains(logged.String(), "update.served_data_lost"); told != serves {
				t.Errorf("the log tells of a loss: %v, want %v", told, serves)
			}
			if taken == serves {
				t.Errorf("the updater took the mark: %v", taken)
			}
		})
	}
}

// Somebody put another release on by hand, and may have worked with it.
func TestAnotherReleaseEndsTheMark(t *testing.T) {
	for _, running := range []string{"0.28.0", "0.30.0"} {
		t.Run(running, func(t *testing.T) {
			f := markedAndCut(t, notServing)
			writeFile(t, filepath.Join(f.dataDir, "installed"), "v"+running)
			f.updater.Running = running
			f.healthy = func(string) bool { return false }
			f.noCopies()
			if _, err := f.updater.Run(t.Context()); err == nil {
				t.Error("Run succeeded with a release that does not come up")
			}
			if got := f.read(t, "widget.db"); got != "of the new release" {
				t.Errorf("widget.db = %q", got)
			}
			if left := f.marks(t); slices.Contains(left, unansweredFile) || slices.Contains(left, undoingFile) {
				t.Errorf("left: %v", left)
			}
		})
	}
}

// The updater's folder is gone, and the mark it had taken keeps the service from starting.
func TestAnUpdateRunClearsALeftMarkAway(t *testing.T) {
	for _, name := range []string{unansweredFile, undoingFile, answeredFile} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.29.0", "v0.29.0")
			writeFile(t, filepath.Join(f.dataDir, name), "{}")
			err := update.CheckState(f.updater.Product, f.dataDir)
			if (err != nil) != (name == undoingFile) || err != nil && !strings.Contains(err.Error(), f.updater.Product.RunUpdate()) {
				t.Errorf("CheckState = %v", err)
			}
			if _, err = f.updater.Run(t.Context()); err == nil {
				t.Errorf("Run = %v, want nothing newer", err)
			}
			if left := f.marks(t); slices.Contains(left, unansweredFile) || slices.Contains(left, undoingFile) {
				t.Errorf("left: %v", left)
			}
			if err = update.CheckState(f.updater.Product, f.dataDir); err != nil {
				t.Error(err)
			}
			if err = f.answer(); err != nil {
				t.Errorf("a release that started before the run does not serve: %v", err)
			}
			if left := f.marks(t); len(left) != 0 {
				t.Errorf("left once a release serves: %v", left)
			}
		})
	}
}

// The old release starts at the boot, before the updater has dropped the mark of the update
// that was cut off. Its data are still its own, so it serves.
func TestAReleaseThatSawTheMarkServesOnceItIsDropped(t *testing.T) {
	f := markedAndCut(t, notServing)
	writeFile(t, filepath.Join(f.dataDir, "installed"), "v0.28.0")
	f.updater.Running = "0.28.0"
	if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
		t.Fatal(err)
	}
	served := false
	f.healthy = func(string) bool {
		if !served {
			if err := f.answer(); err != nil {
				t.Errorf("the old release does not serve: %v", err)
			}
			served = true
		}
		return true
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Errorf("Run = %v", err)
	}
	if !served {
		t.Error("nobody asked the old release")
	}
}

// What one update leaves for a release must not let one of a later update serve on data
// that were replaced.
func TestALeftMarkDoesNotSpeakForALaterUpdate(t *testing.T) {
	for name, move := range map[string]func(*update.Updater){"swapped": func(*update.Updater) {}, "one by one": update.SetOneByOne} {
		t.Run(name, func(t *testing.T) {
			f := marking(t)
			move(f.updater)
			f.noCopies()
			writeFile(t, filepath.Join(f.dataDir, answeredFile), "{}")
			f.healthy = func(version string) bool {
				if version != "0.29.0" {
					return true
				}
				if got := f.marks(t); !slices.Equal(got, []string{unansweredFile}) {
					t.Errorf("marks: %v, want only the new one", got)
				}
				if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
					t.Error(err)
				}
				return false
			}
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, true)
			if err = f.answer(); err == nil {
				t.Error("a release that started before the data were replaced serves")
			}
		})
	}
}

// An update that ends well hands over the mark of a release that never took it. The mark of
// the next one counts all the same after a power cut.
func TestTheMarkOfTheNextUpdateCounts(t *testing.T) {
	f := marking(t)
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.marks(t); !slices.Equal(got, []string{answeredFile}) {
		t.Fatalf("marks: %v, want the one handed over", got)
	}
	f.updater.Running, f.updater.Source = "0.29.0", fakeSource{latest: "v0.30.0"}
	f.healthy = func(string) bool {
		if got := f.marks(t); !slices.Equal(got, []string{unansweredFile}) {
			t.Errorf("marks: %v, want only the new one", got)
		}
		writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
		panic(powerCut{})
	}
	if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
		t.Fatal("the new release was not started")
	}
	f.updater.Running = afterCut(f, "0.29.0")
	f.healthy = func(version string) bool { return version != "0.30.0" }
	f.noCopies()
	_, err := f.updater.Run(t.Context())
	f.assertWentBack(t, err, true)
	if got := f.read(t, "installed"); got != "v0.29.0" {
		t.Errorf("%s is installed, want v0.29.0", got)
	}
}

// A copy of the data is kept, so nothing would be lost. But a release that is still starting
// must not begin to serve on data that are being replaced.
func TestNoReleaseBeginsToServeWhileDataAreReplaced(t *testing.T) {
	for how, move := range map[string]func(*update.Updater){"swapped": func(*update.Updater) {}, "one by one": update.SetOneByOne} {
		for name, begin := range map[string]func(t *testing.T) *fixture{
			"in the same run": func(t *testing.T) *fixture {
				t.Helper()
				f := marking(t)
				f.healthy = func(version string) bool {
					if version == "0.29.0" {
						if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
							t.Error(err)
						}
						writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
					}
					return version != "0.29.0"
				}
				return f
			},
			"after a cut": func(t *testing.T) *fixture {
				t.Helper()
				return markedAndCut(t, notServing)
			},
			"after a cut, handed over first": func(t *testing.T) *fixture {
				t.Helper()
				f := markedAndCut(t, notServing)
				writeFile(t, filepath.Join(f.dataDir, "installed"), "v0.28.0")
				f.updater.Running = "0.28.0"
				before := len(f.method.calls)
				f.healthy = func(string) bool { return slices.Contains(f.method.calls[before:], "reapply v0.28.0") }
				return f
			},
		} {
			t.Run(how+", "+name, func(t *testing.T) {
				f := begin(t)
				move(f.updater)
				tried, changed, taken := 0, false, false
				f.updater.AfterStep = func() {
					if !taken {
						_, err := os.Lstat(filepath.Join(f.dataDir, update.MixedName))
						taken = err == nil || slices.Contains(f.marks(t), undoingFile) || changed && f.read(t, "widget.db") == "results"
					}
					if !taken {
						changed = changed || f.read(t, "widget.db") == "of the new release"
						return
					}
					tried++
					if err := f.answer(); err == nil {
						t.Errorf("a release serves, with the marks %v", f.marks(t))
					}
				}
				_, err := f.updater.Run(t.Context())
				f.assertWentBack(t, err, true)
				if tried == 0 {
					t.Error("no release tried")
				}
			})
		}
	}
}

// The updater had taken the mark and was cut off before it replaced anything. Then somebody
// put the older release on.
func TestATakenMarkIsHandedOverToo(t *testing.T) {
	f := markedAndCut(t, notServing)
	f.updater.AfterStep = func() {
		if slices.Contains(f.marks(t), undoingFile) {
			panic(powerCut{})
		}
	}
	if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
		t.Fatal("the updater did not take the mark")
	}
	f.updater.AfterStep, f.updater.Running = nil, "0.28.0"
	writeFile(t, filepath.Join(f.dataDir, "installed"), "v0.28.0")
	served := false
	f.healthy = func(string) bool {
		if !served {
			if err := errors.Join(update.CheckState(f.updater.Product, f.dataDir), f.answer()); err != nil {
				t.Errorf("the old release does not serve: %v", err)
			}
			served = true
		}
		return true
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) || !served {
		t.Errorf("Run = %v, and the old release was asked: %v", err, served)
	}
	if got := f.read(t, "widget.db"); got != "of the new release" {
		t.Errorf("widget.db = %q, want it left alone", got)
	}
}

// The older release was put on again and started by hand. It takes the mark that is handed
// over to it and serves, but does not answer the updater. Its data stay as they are.
func TestAReleaseThatTookTheHandedOverMarkKeepsItsData(t *testing.T) {
	f := markedAndCut(t, notServing)
	writeFile(t, filepath.Join(f.dataDir, "installed"), "v0.28.0")
	f.updater.Running = "0.28.0"
	var lock *instance.Lock
	f.healthy = func(string) bool {
		if lock == nil {
			var err error
			lock, err = instance.Acquire(f.updater.LockDir)
			if err = errors.Join(err, update.CheckState(f.updater.Product, f.dataDir), f.answer()); err != nil {
				t.Errorf("the old release does not serve: %v", err)
			}
			writeFile(t, filepath.Join(f.dataDir, "widget.db"), "worked since")
		}
		return false
	}
	update.SetHolderWait(f.updater, holderPatience)
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("process %d", os.Getpid())) {
		t.Errorf("Run = %v, want it to name this process", err)
	}
	if got := f.read(t, "widget.db"); got != "worked since" {
		t.Errorf("widget.db = %q, want it left alone", got)
	}
	if lock == nil {
		t.Fatal("the old release was not asked")
	}
	if err = lock.Release(); err != nil {
		t.Error(err)
	}
}

// Only a full disk excuses a missing copy, no other error.
func TestAnotherErrorDoesNotExcuseAMissingCopy(t *testing.T) {
	f := markedAndCut(t, notServing)
	update.SetFault(f.updater, func(path string) error {
		if filepath.Base(path) == "current" {
			return &os.PathError{Op: "read", Path: "widget.db", Err: syscall.EIO}
		}
		return nil
	})
	_, err := f.updater.Run(t.Context())
	f.assertWentBack(t, err, false)
}

// Neither side may need room for what it does with the mark.
func TestTheMarkOnAFullDisk(t *testing.T) {
	for name, serves := range map[string]bool{"the release serves": true, "it does not": false} {
		t.Run(name, func(t *testing.T) {
			useSmallDisk(t)
			f := markedAndCut(t, func(f *fixture) {
				fill(t, filepath.Join(filepath.Dir(f.dataDir), "filler"))
				if serves {
					if err := f.answer(); err != nil {
						t.Errorf("Answering: %v", err)
					}
				}
			})
			f.noCopies() // btrfs shares the blocks of a copy, which then fits
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, !serves)
			if !serves {
				wantHeldBack(t, f)
			}
		})
	}
}

// The same on a disk that is full, with nothing made up. A cut between the older data and
// their package leaves no mark: the new release can have worked with them since. So that
// alone may wait until there is room, with the older data live.
func TestGoingBackOnTheMarkWithoutACopySurvivesACut(t *testing.T) {
	useSmallDisk(t)
	waited := 0
	for stop, done := 1, false; !done; stop++ {
		var filler string
		f := markedAndCut(t, func(f *fixture) {
			filler = filepath.Join(filepath.Dir(f.dataDir), "filler")
			fill(t, filler)
		})
		steps := 0
		f.updater.AfterStep = func() {
			if steps++; steps == stop {
				panic(powerCut{})
			}
		}
		done = !cutOff(func() { _, _ = f.updater.Run(t.Context()) })
		f.updater.AfterStep = nil
		if !done {
			f.updater.Running = afterCut(f, "0.28.0")
			_, err := f.updater.Run(t.Context())
			if err != nil && strings.Contains(err.Error(), "no copy of it could be made") && f.read(t, "widget.db") == "results" {
				waited++
				if err = os.Remove(filler); err != nil {
					t.Fatal(err)
				}
				f.updater.Running = "0.29.0"
				_, err = f.updater.Run(t.Context())
			}
			if err != nil && !errors.Is(err, update.ErrRolledBack) && !errors.Is(err, update.ErrHeld) {
				t.Errorf("cut after step %d: %v", stop, err)
			}
		}
		for name, want := range map[string]string{"installed": "v0.28.0", "widget.db": "results"} {
			if got := f.read(t, name); got != want {
				t.Errorf("cut after step %d: %s = %q, want %q", stop, name, got, want)
			}
		}
		if left := f.marks(t); len(left) != 0 {
			t.Errorf("cut after step %d: left %v", stop, left)
		}
		if err := errors.Join(os.RemoveAll(filler), os.RemoveAll(filepath.Dir(f.dataDir))); err != nil {
			t.Fatal(err)
		}
	}
	if waited > 2 {
		t.Errorf("%d cuts wait for room, want only those between the data and the package", waited)
	}
}

// CheckFinished names the update command to the service's account, so that has to help,
// also with only a status left.
func TestTheUpdateCommandEndsALeftStatus(t *testing.T) {
	f := newFixture(t, "0.29.0", "v0.29.0")
	left := update.Status{At: time.Now().UTC(), Outcome: update.OutcomeUnsettled, From: "0.28.0", To: "0.29.0"}
	if err := update.SaveStatus(f.dataDir, left); err != nil {
		t.Fatal(err)
	}
	if err := update.RunScheduled(t.Context(), f.updater); err != nil {
		t.Fatal(err)
	}
	if last, _, err := update.LoadStatus(f.dataDir); err != nil || last.Outcome == update.OutcomeUnsettled {
		t.Errorf("status = %+v, %v; want it ended", last, err)
	}
}

// The new release refused for room, and the power failed before the updater undid that.
// The refusal is then no reason to replace the data without a copy.
func TestARefusalBeforeACutDoesNotGiveUpTheData(t *testing.T) {
	another := errors.New("another error, not a full disk")
	for name, test := range map[string]struct {
		between func(f *fixture) error
		running string
		fault   error
	}{
		"the copy fails for another reason": {running: "0.29.0", fault: another},
		"the old release worked since":      {between: (*fixture).answer, running: "0.28.0", fault: another},
		"it did, and the disk is full":      {between: (*fixture).answer, running: "0.28.0", fault: noRoomLeft()},
		"and then the new one was put on":   {between: (*fixture).answer, running: "0.29.0", fault: noRoomLeft()},
	} {
		t.Run(name, func(t *testing.T) {
			f := markedAndCut(t, func(f *fixture) {
				update.NextStart()
				startWith(t, f, tooMuch)
			})
			writeFile(t, filepath.Join(f.dataDir, "widget.db"), "worked since")
			if test.between != nil {
				if err := test.between(f); err != nil {
					t.Fatal(err)
				}
			}
			f.updater.Running = test.running
			f.healthy = func(string) bool { return false }
			update.SetFault(f.updater, func(string) error { return test.fault })
			if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "the data is not replaced") {
				t.Errorf("Run = %v, want the data left alone", err)
			}
			if got := f.read(t, "widget.db"); got != "worked since" {
				t.Errorf("widget.db = %q, want it left alone", got)
			}
		})
	}
}

// The older data are back, but their release does not come up. The message says where the
// newer ones are only if there is a copy.
func TestTheMessageNamesOnlyACopyThatIsThere(t *testing.T) {
	for name, copied := range map[string]bool{"with a copy": true, "without one": false} {
		t.Run(name, func(t *testing.T) {
			f := marking(t)
			f.healthy = func(string) bool { return false }
			if !copied {
				f.noCopies()
			}
			_, err := f.updater.Run(t.Context())
			if err == nil {
				t.Fatal("Run succeeded")
			}
			if kept := strings.Contains(err.Error(), "the data that was replaced is kept in"); kept != copied {
				t.Errorf("Run = %v; it names a copy: %v, want %v", err, kept, copied)
			}
			if none := strings.Contains(err.Error(), "no copy could be made of the data that was replaced"); none == copied {
				t.Errorf("Run = %v; it says that there is no copy: %v", err, none)
			}
		})
	}
}

// An undoing without a copy was cut off before it replaced anything, and there is room for
// one at the next try, where it has another name.
func TestTheMessageNamesTheCopyOfALaterTry(t *testing.T) {
	f := marking(t)
	f.healthy = func(string) bool { return false }
	f.noCopies()
	f.updater.AfterStep = func() {
		if begun, _ := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "state.restoring")); len(begun) != 0 {
			panic(powerCut{})
		}
	}
	if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
		t.Fatal("no undoing began")
	}
	f.updater.Running, f.updater.AfterStep = afterCut(f, "0.28.0"), nil
	update.SetFault(f.updater, nil)
	if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "the data that was replaced is kept in") {
		t.Errorf("Run = %v, want it to name the copy", err)
	}
}

// A rollback after an update that went back without a copy has nothing to do with it.
func TestALaterRollbackTellsOfNoLoss(t *testing.T) {
	f := updated(t)
	f.noCopies()
	f.updater.Source = fakeSource{latest: "v0.30.0"}
	f.healthy = func(version string) bool { return version != "0.30.0" }
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the update undone", err)
	}
	update.SetFault(f.updater, nil)
	var logged strings.Builder
	f.updater.Log = slog.New(slog.NewTextHandler(&logged, nil))
	requestRollback(t, f.dataDir)
	if _, err := f.updater.Run(t.Context()); err != nil || f.read(t, "installed") != "v0.28.0" {
		t.Fatalf("Run = %v with %s installed, want the rollback", err, f.read(t, "installed"))
	}
	if strings.Contains(logged.String(), "update.served_data_lost") {
		t.Error("the log tells of data that were lost")
	}
}

// Windows cannot put on the disk that a name is gone, so after a power cut the mark can be
// back under its old name. Once the release serves it must say nothing.
func TestAMarkThatComesBackSaysNothing(t *testing.T) {
	f := markedAndCut(t, notServing)
	mark, back := filepath.Join(f.dataDir, unansweredFile), filepath.Join(t.TempDir(), "back")
	if err := os.Link(mark, back); err != nil {
		t.Fatal(err)
	}
	if err := f.answer(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.dataDir, "widget.db"), "worked since")
	if err := os.Rename(back, mark); err != nil {
		t.Fatal(err)
	}
	f.noCopies()
	_, err := f.updater.Run(t.Context())
	if err == nil || f.read(t, "widget.db") != "worked since" {
		t.Errorf("Run = %v, and widget.db = %q; want it left alone", err, f.read(t, "widget.db"))
	}
}

// A release that has answered stays when its data cannot be kept, and it goes on serving:
// whoever has to make room may need it.
func TestARefusedUndoLeavesTheServiceRunning(t *testing.T) {
	for name, down := range map[string]bool{"it ran before the update": false, "it was stopped before": true} {
		t.Run(name, func(t *testing.T) {
			f := stoppedFixture(t)
			f.method.down = down
			f.noCopies()
			f.healthy = func(version string) bool {
				if version == "0.29.0" {
					writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
					if err := f.answer(); err != nil {
						t.Error(err)
					}
				}
				panic(powerCut{})
			}
			if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
				t.Fatal("the new release was not started")
			}
			f.updater.Running = afterCut(f, "0.28.0")
			f.healthy = func(version string) bool { return version != "0.29.0" }
			f.method.calls = nil
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, false)
			if last := f.method.calls[len(f.method.calls)-1]; (last == "stop") != down {
				t.Errorf("calls = %v, was it stopped before the update: %v", f.method.calls, down)
			}
			update.SetFault(f.updater, nil)
			_, err = f.updater.Run(t.Context())
			f.assertWentBack(t, err, true)
		})
	}
}
