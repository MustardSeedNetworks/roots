// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// One started by hand does not end with the service. Whether there is a copy or not, and
// whether it serves already or not, its data are not replaced.
func TestDataInUseByHandAreNotReplaced(t *testing.T) {
	for name, test := range map[string]struct {
		cut, copied, serves, oneByOne bool
	}{
		"after a cut, without a copy":            {cut: true},
		"after a cut, with a copy":               {cut: true, copied: true},
		"after a cut, with a copy, serving":      {cut: true, copied: true, serves: true},
		"in the same run, without a copy":        {},
		"in the same run, with a copy":           {copied: true},
		"in the same run, with a copy, serving":  {copied: true, serves: true},
		"in the same run, one by one, with that": {copied: true, serves: true, oneByOne: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // each waits for the holder to end
			var lock *instance.Lock
			start := func(f *fixture) {
				if lock != nil {
					return
				}
				var err error
				if lock, err = instance.Acquire(f.updater.LockDir); err != nil {
					t.Error(err)
				}
				if test.serves {
					if err = f.answer(); err != nil {
						t.Error(err)
					}
				}
			}
			var f *fixture
			if test.cut {
				f = markedAndCut(t, start)
			} else {
				f = marking(t)
				f.healthy = func(version string) bool {
					if version == "0.29.0" {
						writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
						start(f)
					}
					return version != "0.29.0"
				}
			}
			if !test.copied {
				f.noCopies()
			}
			if test.oneByOne {
				update.SetOneByOne(f.updater)
			}
			update.SetHolderWait(f.updater, holderPatience)
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, false)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("process %d", os.Getpid())) {
				t.Errorf("Run = %v, want it to name this process", err)
			}
			var want []string
			if !test.serves {
				want = []string{unansweredFile}
			}
			if got := f.marks(t); !slices.Equal(got, want) {
				t.Errorf("marks: %v, want %v", got, want)
			}
			if err = lock.Release(); err != nil {
				t.Fatal(err)
			}
			f.updater.Running = afterCut(f, "0.28.0")
			_, err = f.updater.Run(t.Context())
			f.assertWentBack(t, err, true)
		})
	}
}

// The same for a rollback, which has no mark. It ends once the process has.
func TestARollbackDoesNotReplaceDataInUseByHand(t *testing.T) {
	f := updated(t)
	lock, err := instance.Acquire(f.updater.LockDir)
	if err != nil {
		t.Fatal(err)
	}
	requestRollback(t, f.dataDir)
	update.SetHolderWait(f.updater, holderPatience)
	_, err = f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("process %d", os.Getpid())) {
		t.Errorf("Run = %v, want it to name this process", err)
	}
	if got := f.read(t, "widget.db"); got != "migrated" {
		t.Errorf("widget.db = %q, want it left alone", got)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	_, err = f.updater.Run(t.Context())
	t.Logf("Run = %v", err)
	if installed, data := f.read(t, "installed"), f.read(t, "widget.db"); installed != "v0.29.0" || data != "migrated" {
		t.Errorf("%s is installed with %q, want v0.29.0 on its own data", installed, data)
	}
	if last := f.method.calls[len(f.method.calls)-1]; last == "stop" {
		t.Error("the service is down")
	}
}

// onEvent calls do when the updater logs event.
type onEvent struct {
	slog.Handler
	event string
	do    func()
}

func (h onEvent) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h onEvent) Handle(ctx context.Context, r slog.Record) error {
	found := false
	r.Attrs(func(a slog.Attr) bool {
		found = a.Key == "event" && a.Value.String() == h.event
		return !found
	})
	if found {
		h.do()
	}
	return h.Handler.Handle(ctx, r)
}

// heldByHand are the runs that find a process started by hand with the data. The
// function gives that process's lock once it has the data.
func heldByHand(t *testing.T) map[string]func(t *testing.T) (*fixture, func() *instance.Lock) {
	t.Helper()
	acquire := func(t *testing.T, f *fixture) *instance.Lock {
		t.Helper()
		lock, err := instance.Acquire(f.updater.LockDir)
		if err != nil {
			t.Fatal(err)
		}
		return lock
	}
	return map[string]func(t *testing.T) (*fixture, func() *instance.Lock){
		"in the same run": func(t *testing.T) (*fixture, func() *instance.Lock) {
			f := marking(t)
			var lock *instance.Lock
			f.healthy = func(version string) bool {
				if version == "0.29.0" && lock == nil {
					writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
					lock = acquire(t, f)
				}
				return version != "0.29.0"
			}
			return f, func() *instance.Lock { return lock }
		},
		"after a cut": func(t *testing.T) (*fixture, func() *instance.Lock) {
			f := markedAndCut(t, notServing)
			lock := acquire(t, f)
			return f, func() *instance.Lock { return lock }
		},
	}
}

// What the process saves until it ends is in the copy of the data that is replaced.
func TestTheUpdaterWaitsForAProcessStartedByHand(t *testing.T) {
	for name, begin := range heldByHand(t) {
		t.Run(name, func(t *testing.T) {
			f, lock := begin(t)
			var logged strings.Builder
			f.updater.Log = slog.New(onEvent{
				Handler: slog.NewTextHandler(&logged, nil), event: "update.holder_waits",
				do: func() {
					if got := f.marks(t); !slices.Equal(got, []string{unansweredFile}) {
						t.Errorf("marks: %v, want the process free to serve", got)
					}
					writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved at its end")
					if err := errors.Join(f.answer(), lock().Release()); err != nil {
						t.Error(err)
					}
				},
			})
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, true)
			assertCopyTold(t, err, "saved at its end")
			for _, event := range []string{"update.holder_waits", "update.holder_ended"} {
				if n := strings.Count(logged.String(), event+" pid="+strconv.Itoa(os.Getpid())); n != 1 {
					t.Errorf("%s is logged %d times with the process, want once:\n%s", event, n, logged.String())
				}
			}
		})
	}
}

// assertCopyTold checks that err names the folder with the data that were replaced, and says
// that what was saved since the update is there.
func assertCopyTold(t *testing.T, err error, saved string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "what was saved since the update began is in that copy") {
		t.Fatalf("Run = %v, want it to say where the newer data are", err)
	}
	assertKept(t, err, saved)
}

func assertKept(t *testing.T, told error, saved string) {
	t.Helper()
	if told == nil {
		t.Fatal("Run names no copy")
	}
	_, folder, _ := strings.Cut(told.Error(), "is kept in ")
	folder, _, _ = strings.Cut(folder, ")")
	copies, err := filepath.Glob(filepath.Join(folder, "*", "widget.db"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(copies, func(path string) bool {
		raw, readErr := os.ReadFile(path)
		return readErr == nil && string(raw) == saved
	}) {
		t.Errorf("%q is in none of %q", saved, copies)
	}
}

// A release can have answered and ended before the next run. Its data are replaced, and the
// outcome says where they are.
func TestAReleaseThatAnsweredAndEndedIsToldOf(t *testing.T) {
	f := markedAndCut(t, func(f *fixture) {
		if err := f.answer(); err != nil {
			t.Error(err)
		}
	})
	_, err := f.updater.Run(t.Context())
	f.assertWentBack(t, err, true)
	assertCopyTold(t, err, "of the new release")
}

// One that starts when the data have been copied already is not in the copy.
func TestAProcessStartedDuringTheCopyKeepsItsData(t *testing.T) {
	f := markedAndCut(t, notServing)
	var lock *instance.Lock
	f.updater.AfterStep = func() {
		copies, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), "*", "current"))
		if err != nil || lock != nil || len(copies) == 0 {
			return
		}
		if lock, err = instance.Acquire(f.updater.LockDir); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved after the copy")
	}
	update.SetHolderWait(f.updater, holderPatience)
	_, err := f.updater.Run(t.Context())
	if lock == nil {
		t.Fatal("no copy was made")
	}
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("process %d", os.Getpid())) {
		t.Errorf("Run = %v, want it to name this process", err)
	}
	if got := f.read(t, "widget.db"); got != "saved after the copy" {
		t.Errorf("widget.db = %q, want it left alone", got)
	}
	if got := f.marks(t); !slices.Equal(got, []string{unansweredFile}) {
		t.Errorf("marks: %v, want the release to have its mark back", got)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	f.updater.AfterStep, f.updater.Running = nil, afterCut(f, "0.28.0")
	_, err = f.updater.Run(t.Context())
	f.assertWentBack(t, err, true)
	assertKept(t, err, "saved after the copy")
}

// A process that has the data already as the update begins must not lose what it saves.
func TestAnUpdateDoesNotBeginOnDataInUseByHand(t *testing.T) {
	f := marking(t)
	lock, err := instance.Acquire(f.updater.LockDir)
	if err != nil {
		t.Fatal(err)
	}
	update.SetHolderWait(f.updater, holderPatience)
	_, err = f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("process %d", os.Getpid())) {
		t.Errorf("Run = %v, want it to name this process", err)
	}
	if installed, data := f.read(t, "installed"), f.read(t, "widget.db"); installed != "v0.28.0" || data != "results" {
		t.Errorf("%s is installed with %q, want nothing changed", installed, data)
	}
	if last := f.method.calls[len(f.method.calls)-1]; last != "start" {
		t.Errorf("the last call is %q, want the service started again", last)
	}
	if left := f.marks(t); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	st := update.StatusFor(time.Now(), "0.28.0", "", err)
	if st.Outcome != update.OutcomeFailed || st.Cause != update.CauseInUse || st.Process != os.Getpid() || st.To != "0.29.0" {
		t.Errorf("the status is %+v, want it to say what is in use, and by which process", st)
	}
	if shown, found := f.updater.HeldBack(); found {
		t.Errorf("%+v is held back, but it was never installed", shown)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	// Nobody asks for it, so this is an automatic run.
	if got, runErr := f.updater.Run(t.Context()); got != "0.29.0" || runErr != nil {
		t.Errorf("Run = %q, %v, want the update once the process has ended", got, runErr)
	}
}

// Nothing had begun yet, so cuts in that wait say nothing about the release.
func TestCutsInTheWaitBeforeAnUpdateHoldNothingBack(t *testing.T) {
	f := marking(t)
	lock, err := instance.Acquire(f.updater.LockDir)
	if err != nil {
		t.Fatal(err)
	}
	log := f.updater.Log
	f.updater.Log = slog.New(onEvent{
		Handler: slog.NewTextHandler(io.Discard, nil), event: "update.holder_waits", do: func() { panic(powerCut{}) },
	})
	for range 2 {
		if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
			t.Fatal("the updater did not wait")
		}
	}
	f.updater.Log = log
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	if got, runErr := f.updater.Run(t.Context()); got != "0.29.0" || runErr != nil {
		t.Errorf("Run = %q, %v, want the release installed", got, runErr)
	}
}

// Whoever started the update can end the wait.
func TestTheWaitBeforeAnUpdateCanBeInterrupted(t *testing.T) {
	f := marking(t)
	lock, err := instance.Acquire(f.updater.LockDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	f.updater.Log = slog.New(onEvent{
		Handler: slog.NewTextHandler(io.Discard, nil), event: "update.holder_waits", do: interrupt,
	})
	if _, err = f.updater.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v", err)
	}
	if last := f.method.calls[len(f.method.calls)-1]; last != "start" || f.read(t, "installed") != "v0.28.0" {
		t.Errorf("the last call is %q, want the old release started again", last)
	}
}

// Somebody can start the product by hand and end it again between two looks for a holder.
// What it saves would then be in no copy.
func TestNobodyStartsWhileTheDataAreReplaced(t *testing.T) {
	failing := func(f *fixture, serves bool) {
		f.healthy = func(version string) bool {
			if version == "0.29.0" {
				writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
				if serves {
					if err := f.answer(); err != nil && !errors.Is(err, fs.ErrNotExist) {
						t.Error(err)
					}
				}
			}
			return version != "0.29.0"
		}
	}
	for name, begin := range map[string]func(t *testing.T) *fixture{
		"in the same run": func(t *testing.T) *fixture {
			f := marking(t)
			failing(f, false)
			return f
		},
		"in the same run, serving": func(t *testing.T) *fixture {
			f := marking(t)
			failing(f, true)
			return f
		},
		"after a cut": func(t *testing.T) *fixture { return markedAndCut(t, notServing) },
		"after a cut, serving": func(t *testing.T) *fixture {
			return markedAndCut(t, func(f *fixture) {
				if err := f.answer(); err != nil {
					t.Error(err)
				}
			})
		},
		"a rollback": func(t *testing.T) *fixture {
			f := updated(t)
			requestRollback(t, f.dataDir)
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := begin(t)
			tried, saved := 0, false
			live := ""
			f.updater.AfterStep = func() {
				copies, _ := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".*", "current"))
				partial, _ := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".*", "current.partial"))
				if len(copies)+len(partial) == 0 || saved {
					return
				}
				if live == "" {
					live = f.read(t, "widget.db")
				}
				now, err := os.ReadFile(filepath.Join(f.dataDir, "widget.db"))
				if err != nil || string(now) != live {
					return // they are replaced
				}
				tried++
				lock, err := instance.Acquire(f.updater.LockDir)
				if err != nil {
					t.Fatal(err)
				}
				if update.CheckState(f.updater.Product, f.dataDir) == nil {
					saved = true
					writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved by hand")
				}
				if err = lock.Release(); err != nil {
					t.Fatal(err)
				}
			}
			_, err := f.updater.Run(t.Context())
			t.Logf("Run = %v", err)
			if tried == 0 {
				t.Fatal("no step came between the copy and the swap")
			}
			if saved {
				kept := false
				all := os.DirFS(filepath.Dir(f.dataDir))
				_ = fs.WalkDir(all, ".", func(name string, _ fs.DirEntry, _ error) error {
					raw, readErr := fs.ReadFile(all, name)
					kept = kept || readErr == nil && string(raw) == "saved by hand"
					return nil
				})
				t.Errorf("the product starts by hand while its data are replaced; what it saved is still somewhere: %v", kept)
			}
			if got := f.read(t, "widget.db"); got != "results" {
				t.Errorf("widget.db = %q, want the older data", got)
			}
			if left := f.marks(t); len(left) != 0 {
				t.Errorf("left: %v", left)
			}
			if err = update.CheckState(f.updater.Product, f.dataDir); err != nil {
				t.Errorf("nothing starts any more: %v", err)
			}
		})
	}
}

// Whatever cuts the updater off while everybody is shut out: a release that had served, or
// one of a rollback, never gets a mark that says it has not answered.
func TestTheEmptyMarkNeverSaysThatAReleaseHasNotAnswered(t *testing.T) {
	for name, begin := range map[string]func(t *testing.T) *fixture{
		"an undoing": func(t *testing.T) *fixture {
			return markedAndCut(t, func(f *fixture) {
				if err := f.answer(); err != nil {
					t.Error(err)
				}
			})
		},
		"a rollback": func(t *testing.T) *fixture {
			f := updated(t)
			requestRollback(t, f.dataDir)
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := begin(t)
			f.updater.AfterStep = func() {
				if slices.Contains(f.marks(t), undoingFile) {
					panic(powerCut{})
				}
			}
			if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
				t.Fatal("nobody was shut out")
			}
			if update.CheckState(f.updater.Product, f.dataDir) == nil {
				t.Error("the product starts before a run has looked after the data")
			}
			f.updater.AfterStep = func() {
				if slices.Contains(f.marks(t), unansweredFile) {
					t.Error("there is a mark that the release has not answered")
				}
			}
			f.updater.Running = afterCut(f, f.updater.Running)
			_, err := f.updater.Run(t.Context())
			t.Logf("Run = %v", err)
			if got := f.read(t, "widget.db"); got != "results" {
				t.Errorf("widget.db = %q, want the older data", got)
			}
			if left := f.marks(t); len(left) != 0 {
				t.Errorf("left: %v", left)
			}
		})
	}
}

// The host can go down while the updater waits.
func TestACutWhileTheUpdaterWaits(t *testing.T) {
	for name, begin := range heldByHand(t) {
		t.Run(name, func(t *testing.T) {
			f, lock := begin(t)
			log := f.updater.Log
			f.updater.Log = slog.New(onEvent{
				Handler: slog.NewTextHandler(io.Discard, nil), event: "update.holder_waits", do: func() { panic(powerCut{}) },
			})
			if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
				t.Fatal("the updater did not wait")
			}
			f.updater.Log = log
			if got := f.read(t, "widget.db"); got != "of the new release" {
				t.Errorf("widget.db = %q, want it left alone", got)
			}
			if err := lock().Release(); err != nil {
				t.Fatal(err)
			}
			f.updater.Running = afterCut(f, "0.28.0")
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, true)
			if left := f.marks(t); len(left) != 0 {
				t.Errorf("left: %v", left)
			}
		})
	}
}

// A host may end an update after 65 minutes. The release it goes back to can take
// [update.StartLimit] of that.
func TestTheWaitLeavesTimeToStart(t *testing.T) {
	began := time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC)
	for after, want := range map[time.Duration]time.Duration{
		time.Minute: 11 * time.Minute, 25 * time.Minute: 30 * time.Minute, 40 * time.Minute: 30 * time.Minute,
	} {
		if got := update.HolderDeadline(began, began.Add(after)).Sub(began); got != want {
			t.Errorf("a wait that begins after %s ends after %s, want %s", after, got, want)
		}
	}
}

func TestAnUpdaterNeedsTheInstanceLock(t *testing.T) {
	f := marking(t)
	f.updater.LockDir = ""
	if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "LockDir") {
		t.Errorf("Run = %v", err)
	}
	f.assertUntouched(t)
}
