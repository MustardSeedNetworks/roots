// SPDX-License-Identifier: BUSL-1.1

//go:build linux || darwin || windows

package update_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/flush"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// smallDiskMB is little more than an update of a megabyte of data asks for.
const smallDiskMB = 480

// A release that never comes up fills the disk to the last byte, in the data or
// beside it. The old one has to come back by itself, and what was revoked since
// must not work again.
func TestAFullDiskDoesNotBarTheWayBack(t *testing.T) {
	for name, where := range map[string]func(*fixture) string{
		"with its data": func(f *fixture) string { return filepath.Join(f.dataDir, "filler") },
		"beside it":     func(f *fixture) string { return filepath.Join(filepath.Dir(f.dataDir), "filler") },
	} {
		t.Run(name, func(t *testing.T) {
			useSmallDisk(t)
			f := newFixture(t, "0.28.0", "v0.29.0")
			token := filepath.Join(f.dataDir, "token")
			writeFile(t, token, "works")
			writeFile(t, filepath.Join(f.dataDir, "data"), strings.Repeat("x", 1<<20))
			f.updater.AfterRestore = func(_ context.Context, newer, prepared string) error {
				state, err := os.ReadFile(filepath.Join(newer, "token"))
				if string(state) == "revoked" {
					writeFile(t, filepath.Join(prepared, "token"), "revoked")
				}
				return err
			}
			f.healthy = func(version string) bool {
				if version != "0.29.0" {
					return true
				}
				if len(heldFiles(t, f)) != 2 {
					t.Error("no room is held while the new release starts")
				}
				writeFile(t, token, "revoked")
				fill(t, where(f))
				return false
			}
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
				t.Fatalf("Run = %v, want the old release back", err)
			}
			for name, want := range map[string]string{"installed": "v0.28.0", "widget.db": "results", "token": "revoked"} {
				if got := f.read(t, name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			wantHeldBack(t, f)
			if left := heldFiles(t, f); len(left) != 0 {
				t.Errorf("the room is still held: %v", left)
			}
		})
	}
}

// The data can be on a disk of its own, and the updater's folder on another. The
// room held there is no help when the disk of the data is full.
func TestAFullDiskOfItsOwnDoesNotBarTheWayBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the updater's folder is beside the data, on the same volume")
	}
	update.TakeRealRoom(t)
	disk := smallDisk(t, smallDiskMB)
	f := newFixture(t, "0.28.0", "v0.29.0")
	if err := os.CopyFS(disk, os.DirFS(f.dataDir)); err != nil {
		t.Fatal(err)
	}
	f.dataDir, f.method.dataDir, f.updater.DataDir = disk, disk, disk
	ownPlace(t, disk)
	f.healthy = func(version string) bool {
		if version == "0.29.0" {
			writeFile(t, filepath.Join(disk, "widget.db"), "migrated")
			fill(t, filepath.Join(disk, "filler"))
		}
		return version != "0.29.0"
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the old release back", err)
	}
	wantHeldBack(t, f)
	for name, want := range map[string]string{"installed": "v0.28.0", "widget.db": "results"} {
		if got := f.read(t, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// The disk of the data can be too full for what the new release makes of it, while the
// updater's has room. That is no fault of the release: it waits for that disk.
func TestAFullDiskOfTheDataIsWaitedFor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the updater's folder is beside the data, on the same volume")
	}
	update.TakeRealRoom(t)
	disk := smallDisk(t, smallDiskMB)
	f := newFixture(t, "0.28.0", "v0.29.0")
	if err := os.CopyFS(disk, os.DirFS(f.dataDir)); err != nil {
		t.Fatal(err)
	}
	f.dataDir, f.method.dataDir, f.updater.DataDir = disk, disk, disk
	ownPlace(t, disk)
	// The updater's own records are nothing beside it.
	writeFile(t, filepath.Join(disk, "data"), strings.Repeat("x", 1<<20))
	const taken, grows = 200 << 20, 100 << 20 // together with what is kept free, more than the disk has
	filler := filepath.Join(disk, "filler")
	f.updater.Product.KeepOnRollback = []string{"filler"}
	if err := os.WriteFile(filler, make([]byte, taken), 0o600); err != nil {
		t.Fatal(err)
	}
	enough := false
	f.healthy = func(version string) bool {
		if version != "0.29.0" {
			return true
		}
		update.NextStart()
		checkErr := f.updater.Product.CheckUndoRoom(disk, version, grows)
		refused, ok := errors.AsType[*update.NoRoomError](checkErr)
		if ok == enough || !ok && checkErr != nil {
			t.Errorf("CheckUndoRoom = %v, room: %v", checkErr, enough)
		}
		if ok {
			if err := update.RefuseForRoom(disk, version, refused); err != nil {
				t.Error(err)
			}
			// An earlier release takes that file for a refusal about the other disk.
			if _, err := os.Lstat(filepath.Join(disk, "update-no-room.json")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the refusal is where an earlier release reads it: %v", err)
			}
		}
		return !ok
	}
	_, err := f.updater.Run(t.Context())
	if !errors.Is(err, update.ErrRolledBack) || !strings.Contains(err.Error(), disk+" has ") || !strings.Contains(err.Error(), "MB more") {
		t.Fatalf("Run = %v, want the old release back, the disk and what to free", err)
	}
	shown := wantUndone(t, f, "0.28.0", "0.29.0")
	if shown.Cause != update.CauseNoDataRoom || !shown.Until.IsZero() || shown.Room <= grows || shown.RoomPlace != disk {
		t.Errorf("shown %+v, want a wait for %s", shown, disk)
	}
	f.method.calls = nil
	for range 2 {
		if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) || !strings.Contains(err.Error(), disk+" has ") {
			t.Fatalf("Run = %v, want ErrHeld and the disk", err)
		}
	}
	if len(f.method.calls) != 0 {
		t.Errorf("without room the service was touched: %v", f.method.calls)
	}
	if err = errors.Join(os.Remove(filler), update.WriteOutDeleted(disk)); err != nil {
		t.Fatal(err)
	}
	// Enough for the data as it was, and not for twice as much of it.
	update.SetFreeSpace(f.updater, shown.Room+grows/2)
	more := filepath.Join(disk, "more")
	writeFile(t, more, strings.Repeat("x", 1<<20))
	if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
		t.Fatalf("with more data, Run = %v, want ErrHeld", err)
	}
	if err = os.Remove(more); err != nil {
		t.Fatal(err)
	}
	enough = true
	if got, runErr := f.updater.Run(t.Context()); runErr != nil || got != "0.29.0" {
		t.Errorf("with room, Run = %q, %v; want 0.29.0", got, runErr)
	}
}

// A release that refuses may have used up what is held beside the data, and the disk fills to
// the last byte after that. The word that nothing is held any more must not be in the way,
// whichever way the update ends.
func TestAFullDiskWithNothingHeldBesideTheData(t *testing.T) {
	for name, test := range map[string]struct {
		healthy, cut bool
		installed    string
		want         error
	}{
		"it is undone":           {installed: "v0.28.0", want: update.ErrRolledBack},
		"it is installed":        {installed: "v0.29.0", healthy: true},
		"another one was put on": {installed: "v0.30.0", cut: true, want: update.ErrSuperseded},
	} {
		t.Run(name, func(t *testing.T) {
			useSmallDisk(t)
			f := newFixture(t, "0.28.0", "v0.29.0")
			f.healthy = func(version string) bool {
				if version != "0.29.0" {
					return true
				}
				if err := os.Remove(filepath.Join(f.dataDir, "update-held-room")); err != nil {
					t.Error(err)
				}
				if test.cut { // its package takes the place of this one
					writeFile(t, filepath.Join(f.dataDir, "installed"), test.installed)
				}
				fill(t, filepath.Join(filepath.Dir(f.dataDir), "filler"))
				if test.cut {
					panic(powerCut{})
				}
				return test.healthy
			}
			var err error
			if cut := cutOff(func() { _, err = f.updater.Run(t.Context()) }); cut != test.cut {
				t.Fatalf("cut off: %v", cut)
			}
			if test.cut {
				f.updater.Running = strings.TrimPrefix(test.installed, "v")
				_, err = f.updater.Run(t.Context())
			}
			if !errors.Is(err, test.want) {
				t.Errorf("Run = %v, want %v", err, test.want)
			}
			if got := f.read(t, "installed"); got != test.installed {
				t.Errorf("%s is installed, want %s", got, test.installed)
			}
			if got := f.method.calls[len(f.method.calls)-1]; got == "stop" {
				t.Error("the service is down")
			}
			if left := heldFiles(t, f); len(left) != 0 {
				t.Errorf("the room is still held: %v", left)
			}
		})
	}
}

// Another program can fill the disk to the last byte before the new release's first
// start. That start can leave no mark, but its refusal has to get through. One whose
// first start had room has failed.
func TestARefusalOnAFullDisk(t *testing.T) {
	for name, first := range map[string]bool{"of the first start": true, "of the second": false} {
		t.Run(name, func(t *testing.T) {
			useSmallDisk(t)
			f := newFixture(t, "0.28.0", "v0.29.0")
			f.healthy = func(version string) bool {
				if version != "0.29.0" {
					return true
				}
				if !first {
					update.NextStart()
					startWith(t, f, 1)
				}
				fill(t, filepath.Join(filepath.Dir(f.dataDir), "filler"))
				for range 2 {
					update.NextStart()
					startWith(t, f, tooMuch)
				}
				return false
			}
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
				t.Fatalf("Run = %v, want the old release back", err)
			}
			want := update.CauseFailed
			if first {
				want = update.CauseNoRoom
			}
			if shown := wantUndone(t, f, "0.28.0", "0.29.0"); shown.Cause != want || shown.Until.IsZero() != first {
				t.Errorf("shown %+v, want the cause %q", shown, want)
			}
		})
	}
}

// Nothing is left to fall back on then, so what goes back is compared before the new
// data goes. A cut meanwhile changes nothing about that.
func TestDamagedDataDoesNotGoBackWithoutACopy(t *testing.T) {
	useSmallDisk(t)
	for name, prepare := range map[string]func(t *testing.T, f *fixture){
		"at once": func(*testing.T, *fixture) {},
		"after a cut while the entries were moved": func(t *testing.T, f *fixture) {
			update.SetOneByOne(f.updater)
			f.updater.AfterStep = func() {
				if _, err := os.Lstat(filepath.Join(f.dataDir, update.MixedName)); err == nil {
					panic(powerCut{})
				}
			}
			if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
				t.Fatal("the entries were not moved")
			}
			f.updater.Running = afterCut(f, "0.28.0")
		},
	} {
		t.Run(name, func(t *testing.T) {
			filler := ""
			f := markedAndCut(t, func(f *fixture) {
				filler = filepath.Join(filepath.Dir(f.dataDir), "filler")
				fill(t, filler)
			})
			f.noCopies() // one that shares its blocks would fit
			prepare(t, f)
			f.updater.AfterStep = func() {
				found, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "state.prepared", "widget.db"))
				if err != nil {
					t.Error(err)
				}
				for _, ready := range found {
					if err = os.Truncate(ready, 3); err != nil {
						t.Error(err)
					}
				}
			}
			if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "widget.db differs from its copy") {
				t.Errorf("Run = %v, want it to say what is damaged", err)
			}
			if got := f.read(t, "widget.db"); got != "of the new release" {
				t.Errorf("widget.db = %q, want it left alone", got)
			}
			if err := errors.Join(os.Remove(filler), os.RemoveAll(filepath.Dir(f.dataDir))); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A release serves, saves something and fills the disk. Its undoing waits for room, says for
// how much, and no more than that has to be freed. It says so again if the system turns out to
// keep back more than it says.
func TestTheRoomNamedOnAFullDiskIsEnough(t *testing.T) {
	for name, hidden := range map[string]uint64{"all is counted": 0, "some is kept back": 30 << 20} {
		t.Run(name, func(t *testing.T) { namedRoomIsEnough(t, hidden) })
	}
}

func namedRoomIsEnough(t *testing.T, hidden uint64) {
	const saved = "of the new release"
	f, free, err := servedOnAFullDisk(t, saved)
	parent := filepath.Dir(f.dataDir)
	// The release that stays on saves more than was reckoned with, so that is refused again.
	const grown = 32
	_, more := namedRoom(t, f, err)
	free(more + 2*grown)
	writeFile(t, filepath.Join(f.dataDir, "more"), strings.Repeat("x", grown<<20))
	fill(t, filepath.Join(parent, "filler"))
	if hidden > 0 {
		update.CountTooMuch(f.updater, hidden)
	}
	_, err = f.updater.Run(t.Context())
	f.assertWentBack(t, err, false)

	had, more := namedRoom(t, f, err)
	free(more)
	update.SetFault(f.updater, nil)
	if hidden > 0 {
		_, err = f.updater.Run(t.Context())
		f.assertWentBack(t, err, false)
		had, more = namedRoom(t, f, err)
		free(more)
	}
	if left, freeErr := update.FreeSpace(parent); freeErr != nil || left>>20 > uint64(max(had+more+roundedUp, 0)) {
		t.Errorf("%d bytes are free, %v: too many to prove that %d MB are enough", left, freeErr, had+more)
	}
	_, err = f.updater.Run(t.Context())
	f.assertWentBack(t, err, true)
	if !savedSomewhere(t, parent, saved) {
		t.Error("what the release had saved is gone")
	}
}

// No file system keeps that much for itself, so no figure would help.
func TestAFullDiskThatSaysItHasRoom(t *testing.T) {
	f, free, err := servedOnAFullDisk(t, "of the new release")
	_, more := namedRoom(t, f, err)
	free(more + 64)
	writeFile(t, filepath.Join(f.dataDir, "more"), strings.Repeat("x", 32<<20))
	fill(t, filepath.Join(filepath.Dir(f.dataDir), "filler"))
	update.SetFault(f.updater, nil)
	update.CountTooMuch(f.updater, 300<<20)
	_, err = f.updater.Run(t.Context())
	f.assertWentBack(t, err, false)
	if said := err.Error(); !strings.Contains(said, "Look for a quota") || strings.Contains(said, "free at least") || strings.Contains(said, "enough room by now") {
		t.Errorf("Run = %v, want no figure", err)
	}
	update.CountTooMuch(f.updater, 0)
	free(64)
	_, err = f.updater.Run(t.Context())
	f.assertWentBack(t, err, true)
}

// servedOnAFullDisk is an update whose release served, saved something and filled the disk,
// and err, for which it was not undone. free makes room.
func servedOnAFullDisk(t *testing.T, saved string) (f *fixture, free func(megabytes int64), err error) {
	t.Helper()
	megabytes := smallDiskMB
	if runtime.GOOS == "darwin" {
		megabytes = 1500 // of a smaller disk APFS keeps back less than undoSlack
	}
	useDisk(t, megabytes)
	f = marking(t)
	parent := filepath.Dir(f.dataDir)
	writeFile(t, filepath.Join(parent, "bulk"), strings.Repeat("x", (megabytes-smallDiskMB)<<20))
	filler, pieces := filepath.Join(parent, "filler"), 0
	f.healthy = func(version string) bool {
		if version == "0.29.0" {
			writeFile(t, filepath.Join(f.dataDir, "widget.db"), saved)
			if answerErr := f.answer(); answerErr != nil {
				t.Error(answerErr)
			}
			// A full APFS disk frees nothing if a file is shortened, so whole ones go later.
			left, freeErr := update.FreeSpace(parent)
			if freeErr != nil {
				t.Error(freeErr)
			}
			for ; left > 8<<20; left -= 1 << 20 {
				writeFile(t, filler+strconv.Itoa(pieces), strings.Repeat("x", 1<<20))
				pieces++
			}
			fill(t, filler)
		}
		return version != "0.29.0"
	}
	f.noCopies() // one that shares its blocks would fit
	_, err = f.updater.Run(t.Context())
	f.assertWentBack(t, err, false)
	f.updater.Running = "0.29.0"
	f.healthy = func(version string) bool { return version != "0.29.0" }
	return f, func(megabytes int64) {
		t.Helper()
		for ; megabytes > 0; megabytes-- {
			pieces--
			if removeErr := os.Remove(filler + strconv.Itoa(pieces)); removeErr != nil {
				t.Fatal(removeErr)
			}
		}
		if flushErr := update.WriteOutDeleted(parent); flushErr != nil {
			t.Fatal(flushErr)
		}
	}, err
}

// namedRoom is what a run that ended with reason says about the room, also in the status.
// The status needs the room that is held for it, which the one before has used up and a full
// disk doesn't give again. On a full APFS disk of some size not even that room is enough.
func namedRoom(t *testing.T, f *fixture, reason error) (had, more int64) {
	t.Helper()
	st := update.StatusFor(time.Now(), "0.28.0", "", reason)
	_, notHeld := os.Lstat(filepath.Join(f.dataDir, "update-held-room"))
	err := update.SaveOutcome(f.dataDir, st)
	if err == nil {
		st, _, err = update.LoadStatus(f.dataDir)
	}
	if err != nil && (runtime.GOOS != "darwin" && notHeld == nil || !update.DiskFull(err)) {
		t.Fatalf("the outcome cannot be recorded: %v", err)
	}
	named := regexp.MustCompile(`has (\d+) MB free.*free at least (\d+) MB more`).FindStringSubmatch(st.Error)
	if named == nil {
		t.Fatalf("no room is named: %q", st.Error)
	}
	return number(t, named[1]), number(t, named[2])
}

// roundedUp is what may be free beyond the megabytes that were freed: the 4 MB that were held
// for the updater's records, and what the file system counts otherwise.
const roundedUp = 8

func number(t *testing.T, digits string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// btrfs counts a deleted file as free only with its next transaction, the file systems of
// macOS and Windows at once. Neither the update nor the new release may refuse somebody
// who has just made the room they asked for.
func TestRoomJustFreedOnAFullDiskCounts(t *testing.T) {
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("mkfs.btrfs"); err != nil && os.Getenv("CI") == "" {
			t.Skip("no mkfs.btrfs here")
		}
		t.Setenv("SMALL_DISK", "btrfs-mixed")
	}
	useSmallDisk(t)
	if runtime.GOOS == "linux" && flush.Off() {
		t.Skip("btrfs counts right only when the tests flush: set UPDATE_TEST_FLUSH=1")
	}
	f := newFixture(t, "0.28.0", "v0.29.0")
	filler := filepath.Join(filepath.Dir(f.dataDir), "filler")
	noRoom := func(err error) bool {
		_, refused := errors.AsType[*update.NoRoomError](err)
		return refused
	}
	// A refusal needs some for its own records. btrfs counts what was written late as
	// well, and frees at once what never reached the disk.
	takeMost := func() {
		free, err := update.FreeSpace(filepath.Dir(filler))
		if err != nil {
			t.Error(err)
			return
		}
		file, err := os.Create(filler)
		if err == nil {
			block := make([]byte, 1<<20)
			for left := free - 100<<20; err == nil && left > uint64(len(block)); left -= uint64(len(block)) {
				_, err = file.Write(block)
			}
			err = errors.Join(err, file.Close(), update.WriteOutDeleted(filepath.Dir(filler)))
		}
		if err != nil {
			t.Error(err)
		}
	}
	takeMost()
	if _, err := f.updater.Run(t.Context()); !noRoom(err) {
		t.Fatalf("Run = %v on a full disk, want it to ask for room", err)
	}
	if err := os.Remove(filler); err != nil {
		t.Fatal(err)
	}
	f.healthy = func(string) bool {
		check := func() error { return f.updater.Product.CheckUndoRoom(f.dataDir, "v0.29.0", 1) }
		takeMost()
		if err := check(); !noRoom(err) {
			t.Errorf("CheckUndoRoom = %v on a full disk", err)
		}
		if err := os.Remove(filler); err != nil {
			t.Error(err)
		}
		if err := check(); err != nil {
			t.Errorf("CheckUndoRoom = %v after the room was made", err)
		}
		return true
	}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Errorf("Run = %v after the room was made", err)
	}
	if got := f.read(t, "installed"); !strings.HasSuffix(got, "0.29.0") {
		t.Errorf("installed = %q", got)
	}
}

// cutOff reports whether run ended in a power cut.
func cutOff(run func()) (cut bool) {
	defer func() {
		if end := recover(); end != nil {
			if _, cut = end.(powerCut); !cut {
				panic(end)
			}
		}
	}()
	run()
	return false
}

// wantHeldBack wants the update to v0.29.0 not tried again every night.
func wantHeldBack(t *testing.T, f *fixture) {
	t.Helper()
	if held, found := f.updater.HeldBack(); !found || held.Version != "0.29.0" || held.Until.IsZero() {
		t.Errorf("held back: %+v, %v; want 0.29.0 for a while", held, found)
	}
}

// What is free by the updater's own figure can be gone when it asks for it. Then
// the update ends with the service up and nothing left behind.
func TestAnUpdateThatCannotHoldTheRoomEndsEarly(t *testing.T) {
	useSmallDisk(t)
	f := newFixture(t, "0.28.0", "v0.29.0")
	fill(t, filepath.Join(filepath.Dir(f.dataDir), "filler"))
	update.SetFreeSpace(f.updater, 1<<40)
	if _, err := f.updater.Run(t.Context()); err == nil || errors.Is(err, update.ErrRolledBack) {
		t.Errorf("Run = %v, want it refused", err)
	}
	if slices.Contains(f.method.calls, "stop") {
		t.Errorf("the service was touched: %v", f.method.calls)
	}
	if left := heldFiles(t, f); len(left) != 0 {
		t.Errorf("the room is still held: %v", left)
	}
}

// useSmallDisk makes t.TempDir a folder on a small disk. Nothing may have called it before.
func useSmallDisk(t *testing.T) {
	t.Helper()
	useDisk(t, smallDiskMB)
}

func useDisk(t *testing.T, megabytes int) {
	t.Helper()
	update.TakeRealRoom(t)
	disk := smallDisk(t, megabytes)
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} { // the last two on Windows
		t.Setenv(name, disk)
	}
}

// outsideTempDir is a directory from before that. Its parent is its own as well: the
// updater keeps its folders there when a disk mounted on it is the data directory.
func outsideTempDir(t *testing.T) string {
	t.Helper()
	parent, err := os.MkdirTemp("", "small-disk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	dir := filepath.Join(parent, "disk")
	if err = os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fill writes to path until the disk takes no more byte.
func fill(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		if update.DiskFull(err) {
			return
		}
		t.Fatal(err)
	}
	defer file.Close()
	for size := 1 << 20; size > 0; {
		if _, err = file.Write(make([]byte, size)); err == nil {
			err = file.Sync()
		}
		switch {
		case update.DiskFull(err):
			size /= 2
		case err != nil:
			t.Fatal(err)
		}
	}
}
