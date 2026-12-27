// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// tooMuch is more than the disk under a test has.
const tooMuch = 1 << 50

// needsRoom is an update to v0.29.0 whose release refused, as it could not be undone.
func needsRoom(t *testing.T) (f *fixture, asked *int) {
	t.Helper()
	f, asked = newFixture(t, "0.28.0", "v0.29.0"), new(int)
	// The updater's own records are nothing beside it.
	writeFile(t, filepath.Join(f.dataDir, "data"), strings.Repeat("x", 1<<20))
	f.healthy = func(version string) bool {
		if version != "0.29.0" {
			return true
		}
		*asked++
		err := f.updater.Product.CheckUndoRoom(f.dataDir, "v0.29.0", tooMuch)
		refused, ok := errors.AsType[*update.NoRoomError](err)
		if !ok || refused.Need <= 2*tooMuch || refused.Free >= refused.Need {
			t.Errorf("CheckUndoRoom = %v, want a refusal", err)
			return false
		}
		if err = update.RefuseForRoom(f.dataDir, "v0.29.0", refused); err != nil {
			t.Error(err)
		}
		return false
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) || !strings.Contains(err.Error(), "MB more") {
		t.Fatalf("Run = %v, want the update undone, with what to free", err)
	}
	f.method.calls = nil
	return f, asked
}

func TestAReleaseThatCouldNotBeUndoneWaitsForRoom(t *testing.T) {
	f, asked := needsRoom(t)
	if *asked != 1 {
		t.Errorf("the updater asked %d times after a refusal, want no waiting", *asked)
	}
	shown := wantUndone(t, f, "0.28.0", "0.29.0")
	if shown.Cause != update.CauseNoRoom || !shown.Until.IsZero() || shown.Room <= 2*tooMuch || shown.RoomPlace != "" {
		t.Fatalf("shown %+v, want the room it waits for beside the data, and no date", shown)
	}

	update.SetFreeSpace(f.updater, shown.Room-1)
	for range 2 {
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) || !strings.Contains(err.Error(), "MB more") {
			t.Fatalf("automatic Run = %v, want ErrHeld and what to free", err)
		}
	}
	requestInstall(t, f)
	if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "MB more, or install the package by hand") {
		t.Fatalf("requested Run = %v, want what to free and the way past it", err)
	}
	if len(f.method.calls) != 0 {
		t.Errorf("without room the service was touched: %v", f.method.calls)
	}

	f.healthy = func(version string) bool {
		startWith(t, f, 1)
		return version == "0.29.0"
	}
	update.SetFreeSpace(f.updater, shown.Room+shown.Room/100)
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("with room, Run = %q, %v; want 0.29.0", got, err)
	}
	wantUndone(t, f, "0.28.0", "")
	for _, name := range []string{"update-undo-room.json", "update-no-room.json", "update-room-asked.json"} {
		if _, err := os.Lstat(filepath.Join(f.dataDir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is left after the update: %v", name, err)
		}
	}
}

// A cut before the new release was on leaves the old one running on the data that
// has the word about the room. Installed by hand later, the new one is not held to it.
func TestACutUpdateLeavesNoWordAboutRoom(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.healthy = func(version string) bool {
		if version == "0.29.0" {
			panic(powerCut{})
		}
		return true
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = f.updater.Run(t.Context())
	}()
	word := filepath.Join(f.dataDir, "update-undo-room.json")
	if _, err := os.Lstat(word); err != nil {
		t.Fatalf("the cut came too early to say anything: %v", err)
	}
	byHand := func() error { return f.updater.Product.CheckUndoRoom(f.dataDir, "v0.29.0", tooMuch) }
	if _, ok := errors.AsType[*update.NoRoomError](byHand()); !ok {
		t.Fatal("the new release does not ask for room while the update can still be undone")
	}
	f.healthy = func(string) bool { return true }
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Errorf("Run = %v, want the cut settled", err)
	}
	if _, err := os.Lstat(word); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the word about the room is left: %v", err)
	}
	if err := byHand(); err != nil {
		t.Errorf("CheckUndoRoom = %v for a release installed by hand", err)
	}
}

// The data grows while the release waits, and what undoing it needs with it.
func TestTheRoomToWaitForGrowsWithTheData(t *testing.T) {
	f, _ := needsRoom(t)
	room := wantUndone(t, f, "0.28.0", "0.29.0").Room
	writeFile(t, filepath.Join(f.dataDir, "big"), strings.Repeat("x", 1<<19))
	update.SetFreeSpace(f.updater, room+room/100)
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
		t.Errorf("Run = %v, want ErrHeld", err)
	}
	if len(f.method.calls) != 0 {
		t.Errorf("the service was touched: %v", f.method.calls)
	}
}

// Once it was tried again, another failure holds it like any other.
func TestAnotherFailureAfterThereWasRoom(t *testing.T) {
	f, _ := needsRoom(t)
	f.healthy = func(version string) bool { return version != "0.29.0" }
	update.SetFreeSpace(f.updater, 1<<60)
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want it tried and undone", err)
	}
	if shown := wantUndone(t, f, "0.28.0", "0.29.0"); shown.Cause != update.CauseFailed || shown.Until.IsZero() || shown.Room != 0 {
		t.Errorf("shown %+v, want a failure that is held until a date", shown)
	}
}

// The updater of an earlier release does not know every file a refusal can be in, and leaves
// it. It says nothing about the next attempt.
func TestARefusalThatWasLeftIsNotThisAttempts(t *testing.T) {
	for _, name := range []string{"update-no-room.json", "update-no-data-room.json"} {
		f := newFixture(t, "0.28.0", "v0.29.0")
		writeFile(t, filepath.Join(f.dataDir, name), `{"version":"0.29.0","need":1048576}`)
		f.healthy = func(version string) bool { return version != "0.29.0" }
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
			t.Fatalf("%s: Run = %v, want it undone", name, err)
		}
		if shown := wantUndone(t, f, "0.28.0", "0.29.0"); shown.Cause != update.CauseFailed || shown.Until.IsZero() {
			t.Errorf("%s: shown %+v, want a failure that is held until a date", name, shown)
		}
	}
}

// A package or a service manager may start a release that failed once more. What that
// start finds is the first one's doing.
func TestOnlyTheFirstStartCanRefuseForRoom(t *testing.T) {
	const passes, refuses = 1, tooMuch
	for name, test := range map[string]struct {
		starts []uint64 // how much more each start wants to take
		want   update.Cause
	}{
		"it refuses":                         {[]uint64{refuses}, update.CauseNoRoom},
		"the second refuses too":             {[]uint64{refuses, refuses}, update.CauseNoRoom},
		"the second refuses after a failure": {[]uint64{passes, refuses}, update.CauseFailed},
		"the second fails with room":         {[]uint64{refuses, passes}, update.CauseFailed},
		"the third refuses after a failure":  {[]uint64{refuses, passes, refuses}, update.CauseFailed},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			f.healthy = func(version string) bool {
				if version != "0.29.0" {
					return true
				}
				for _, grows := range test.starts {
					update.NextStart()
					startWith(t, f, grows)
				}
				return false
			}
			_, err := f.updater.Run(t.Context())
			if !errors.Is(err, update.ErrRolledBack) {
				t.Fatalf("Run = %v, want the update undone", err)
			}
			shown := wantUndone(t, f, "0.28.0", "0.29.0")
			forRoom := test.want == update.CauseNoRoom
			if shown.Cause != test.want || shown.Until.IsZero() != forRoom || (shown.Room != 0) != forRoom {
				t.Errorf("shown %+v, want the cause %q", shown, test.want)
			}
			if strings.Contains(err.Error(), "MB more") != forRoom || strings.Contains(shown.Reason, "MB more") != forRoom {
				t.Errorf("the reason is %q and %q", err, shown.Reason)
			}
		})
	}
}

// What the first start said counts for its own update, not for the next one.
func TestTheNextUpdateMayRefuseAgain(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	grows := []uint64{1, tooMuch}
	f.healthy = func(version string) bool {
		if version == "0.29.0" && len(grows) != 0 {
			update.NextStart()
			startWith(t, f, grows[0])
			grows = grows[1:]
		}
		return version != "0.29.0"
	}
	f.updater.HealthTimeout = 1
	for _, want := range []update.Cause{update.CauseFailed, update.CauseNoRoom} {
		requestInstall(t, f)
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
			t.Fatalf("Run = %v, want the update undone", err)
		}
		if shown := wantUndone(t, f, "0.28.0", "0.29.0"); shown.Cause != want {
			t.Errorf("shown %+v, want the cause %q", shown, want)
		}
	}
}

// The power fails while the first start changes the data, and after the boot the
// next one finds no room.
func TestARefusalAfterACutIsNotTheReason(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	starts := 0
	f.healthy = func(version string) bool {
		if version != "0.29.0" {
			return true
		}
		update.NextStart()
		if starts++; starts == 1 {
			startWith(t, f, 1)
			panic(powerCut{})
		}
		startWith(t, f, tooMuch)
		return false
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = f.updater.Run(t.Context())
	}()
	f.updater.Running = afterCut(f, "0.28.0")
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) || strings.Contains(err.Error(), "MB more") {
		t.Errorf("Run = %v, want the cut settled and no word about room", err)
	}
	if starts < 2 {
		t.Error("the new release was not started after the cut")
	}
	if shown, found := f.updater.HeldBack(); found && (shown.Cause == update.CauseNoRoom || shown.Room != 0) {
		t.Errorf("held back: %+v, want no wait for room", shown)
	}
}

// Whenever the power fails, what a new release is told to be held is held: it would take
// the room for its own, and the older data would have none to go back.
func TestNoRoomIsPromisedThatIsNotHeld(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.healthy = func(version string) bool { return version != "0.29.0" }
	promised, taken := 0, 0
	f.updater.AfterStep = func() {
		raw, err := os.ReadFile(filepath.Join(f.dataDir, "update-undo-room.json"))
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			t.Error(err)
		}
		held := slices.ContainsFunc(heldFiles(t, f), func(path string) bool { return filepath.Base(path) == "held-room" })
		switch says := strings.Contains(string(raw), `"held":`); {
		case says && !held:
			t.Errorf("nothing is held, and the release is told %s", raw)
		case says:
			promised++
		default:
			taken++
		}
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the update undone", err)
	}
	if promised == 0 || taken == 0 {
		t.Errorf("%d steps with room promised and %d without, want both", promised, taken)
	}
}

// An update that ends before the new release is on leaves nothing for a release that is
// installed by hand later.
func TestAnUpdateThatEndsEarlyLeavesNoWord(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	blocks := filepath.Join(f.dataDir, unansweredFile+".tmp", "in the way")
	if err := os.MkdirAll(blocks, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "record the update") {
		t.Fatalf("Run = %v, want the mark not written", err)
	}
	for _, name := range []string{"update-undo-room.json", "update-held-room", unansweredFile} {
		if _, err := os.Lstat(filepath.Join(f.dataDir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is left: %v", name, err)
		}
	}
}

// A release that somebody installed since and that does not come up can stay so for days.
// The room for an undoing that will not happen is not held for as long.
func TestALaterReleaseThatIsDownHoldsNoRoom(t *testing.T) {
	f := markedAndCut(t, notServing)
	if len(heldFiles(t, f)) != 2 {
		t.Fatal("no room was held")
	}
	f.updater.Running = "0.30.0"
	f.healthy = func(string) bool { return false }
	if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "does not come up") {
		t.Errorf("Run = %v", err)
	}
	if left := heldFiles(t, f); len(left) != 0 {
		t.Errorf("still held: %v", left)
	}
}

// noRoomLeft is what a write gets on a full disk.
func noRoomLeft() error {
	full := syscall.ENOSPC
	if runtime.GOOS == "windows" {
		full = syscall.Errno(112) // ERROR_DISK_FULL
	}
	return &os.PathError{Op: "write", Path: "widget.db", Err: full}
}

// startWith is a start of v0.29.0 that lets the data grow by grows, if it may.
func startWith(t *testing.T, f *fixture, grows uint64) {
	t.Helper()
	err := f.updater.Product.CheckUndoRoom(f.dataDir, "v0.29.0", grows)
	refused, ok := errors.AsType[*update.NoRoomError](err)
	if ok != (grows == tooMuch) || !ok && err != nil {
		t.Errorf("CheckUndoRoom = %v for %d bytes", err, grows)
	}
	if ok {
		if err = update.RefuseForRoom(f.dataDir, "v0.29.0", refused); err != nil {
			t.Error(err)
		}
	}
}

func TestCheckUndoRoomLetsTheRestPass(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	check := func(running string, grows uint64) error {
		return f.updater.Product.CheckUndoRoom(f.dataDir, running, grows)
	}
	if err := check("0.28.0", tooMuch); err != nil {
		t.Errorf("outside an update: %v", err)
	}
	f.healthy = func(version string) bool {
		if version == "0.29.0" {
			if err := check(version, tooMuch); err == nil {
				t.Error("it has room for everything")
			}
			if err := check(version, 1); err != nil {
				t.Errorf("with room: %v", err)
			}
			if err := check("0.30.0", tooMuch); err != nil {
				t.Errorf("a release that is not the one being installed: %v", err)
			}
		}
		return true
	}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := check("0.29.0", tooMuch); err != nil {
		t.Errorf("after the update: %v", err)
	}
	writeFile(t, filepath.Join(f.dataDir, "update-undo-room.json"), "{")
	if err := check("0.29.0", 0); err == nil {
		t.Error("a file that cannot be read says nothing about the room, and was taken for enough")
	}
}

// A new release that ended suddenly leaves the log of its database beside it. The
// old database must not come back beside that log: SQLite would apply it.
func TestUndoingLeavesNoLogOfTheNewerDatabase(t *testing.T) {
	for name, swap := range map[string]func(*update.Updater){
		"in one step": func(*update.Updater) {}, "one by one": update.SetOneByOne,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			swap(f.updater)
			writeFile(t, filepath.Join(f.dataDir, "app.db"), "old")
			f.healthy = func(version string) bool {
				if version != "0.29.0" {
					for _, log := range []string{"app.db-wal", "app.db-shm"} {
						if _, err := os.Lstat(filepath.Join(f.dataDir, log)); !errors.Is(err, os.ErrNotExist) {
							t.Errorf("the old release starts beside %s: %v", log, err)
						}
					}
					if got := f.read(t, "app.db"); got != "old" {
						t.Errorf("app.db = %q", got)
					}
					return true
				}
				writeFile(t, filepath.Join(f.dataDir, "app.db"), "new")
				writeFile(t, filepath.Join(f.dataDir, "app.db-wal"), "not written back")
				writeFile(t, filepath.Join(f.dataDir, "app.db-shm"), "its index")
				return false
			}
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
				t.Fatalf("Run = %v, want the update undone", err)
			}
		})
	}
}

func requestInstall(t *testing.T, f *fixture) {
	t.Helper()
	if err := update.SaveRequest(f.dataDir, update.Request{
		Action: update.ActionInstall, Trigger: update.TriggerRequest, Version: "0.29.0",
	}); err != nil {
		t.Fatal(err)
	}
}
