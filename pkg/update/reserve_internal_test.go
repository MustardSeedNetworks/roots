// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// Most tests only note the room. What they note is what an update really takes.
func TestTheNotedRoomIsWhatIsReallyTaken(t *testing.T) {
	folder, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	const size, blocks = 8<<20 + 1, 1 << 20
	noted, err := noteRoomWithoutTakingIt(folder, "noted", size)
	if err != nil || noted != size {
		t.Fatalf("noted = %d, %v; want %d", noted, err, size)
	}
	taken, err := reserve(folder, "taken", size)
	if err != nil || taken < noted || taken > noted+blocks {
		t.Errorf("taken = %d, %v; want the %d that are noted, in whole blocks", taken, err, noted)
	}
	for _, name := range []string{"noted", "taken"} {
		if _, err = folder.Lstat(name); err != nil {
			t.Error(err)
		}
	}
}

func TestTheRoomToGoBackIsReallyHeld(t *testing.T) {
	TakeRealRoom(t)
	place := t.TempDir()
	u := &Updater{place: place, Log: slog.New(slog.DiscardHandler)}
	const size = 8 << 20
	held, err := u.holdRoom(t.Context(), place, size)
	if err != nil || held != size+wayBackRoom {
		t.Fatalf("holdRoom = %d, %v; want %d held", held, err, size+wayBackRoom)
	}
	file, err := os.Open(filepath.Join(place, heldName))
	if err != nil {
		t.Fatal(err)
	}
	got, err := allocated(file)
	if err = errors.Join(err, file.Close()); err != nil || got < size+wayBackRoom {
		t.Errorf("%d bytes are allocated, %v; want at least %d", got, err, size+wayBackRoom)
	}
	for range 2 {
		if err = letRoomGo(place); err != nil {
			t.Error(err)
		}
	}
	wantEmpty(t, place)
}

// After the undoing its copy of the data is live, and the data it replaced is kept.
func TestARefusalCountsOnlyWhatBecomesFree(t *testing.T) {
	work, dataDir := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(work, stateName), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{filepath.Join(stateName, "data"): 3 << 20, "package": 5 << 20} {
		if err := os.WriteFile(filepath.Join(work, name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	u := &Updater{DataDir: dataDir, freeSpace: func(string) (uint64, error) { return 10 << 20, nil }}
	if err := u.offerUndoRoom(work, "0.29.0", 0); err != nil {
		t.Fatal(err)
	}
	if err := RefuseForRoom(dataDir, "v0.29.0", &NoRoomError{Need: 100 << 20}); err != nil {
		t.Fatal(err)
	}
	err := u.roomCause(work, "0.29.0", nil)
	if refused, ok := errors.AsType[*NoRoomError](err); !ok || refused.Free != 15<<20 || refused.Need != 108<<20 {
		t.Errorf("roomCause = %v, want 15 MB free and 108 MB needed", err)
	}
}

// An earlier start of the same release may have left the other one.
func TestOnlyTheLastRefusalStands(t *testing.T) {
	for _, onData := range []bool{false, true} {
		dataDir := t.TempDir()
		for i, about := range []bool{!onData, onData} {
			if err := RefuseForRoom(dataDir, "v0.29.0", &NoRoomError{Need: uint64(i+1) << 20, onData: about}); err != nil {
				t.Fatal(err)
			}
		}
		u := &Updater{DataDir: dataDir}
		said, got, refused := u.refusal("0.29.0")
		if !refused || got != onData || said.Need != 2<<20 {
			t.Errorf("refusal = %+v, about the data's disk: %v, refused: %v; want the last one, %v", said, got, refused, onData)
		}
	}
}

func TestADamagedCopyIsNotTheSame(t *testing.T) {
	want, got := t.TempDir(), filepath.Join(t.TempDir(), "copy")
	for name, body := range map[string]string{"db": "0123456789", "kept": "old"} {
		if err := os.WriteFile(filepath.Join(want, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	skip := func(name string) bool { return name == "kept" }
	if err := copyTree(want, got, skip, func() {}); err != nil {
		t.Fatal(err)
	}
	if err := sameFiles(want, got, skip); err != nil {
		t.Errorf("a whole copy: %v", err)
	}
	for _, body := range []string{"012345678", "0123456780", "01234567890"} {
		if err := os.WriteFile(filepath.Join(got, "db"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := sameFiles(want, got, skip); err == nil {
			t.Errorf("%q passes for the copy", body)
		}
	}
	if err := errors.Join(os.Remove(filepath.Join(got, "db")), os.WriteFile(filepath.Join(got, "db"), []byte("0123456789"), 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, extra := range []string{"left", "kept"} {
		if err := os.WriteFile(filepath.Join(got, extra), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := sameFiles(want, got, skip); err == nil && extra == "left" {
			t.Error("a file that the copy does not have passes")
		}
		if err := os.Remove(filepath.Join(got, extra)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(got, "db")); err != nil {
		t.Fatal(err)
	}
	if err := sameFiles(want, got, skip); err == nil {
		t.Error("a missing file passes")
	}
}

func TestMoreRoomThanThereIsIsNotHeld(t *testing.T) {
	TakeRealRoom(t)
	place := t.TempDir()
	u := &Updater{place: place, Log: slog.New(slog.DiscardHandler)}
	free, err := u.free(u.place, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = u.holdRoom(t.Context(), place, free+1<<33)
	if refused, ok := errors.AsType[*NoRoomError](err); !ok || refused.Free > refused.Need {
		t.Errorf("holdRoom = %v, want a NoRoomError", err)
	}
	wantEmpty(t, place)
}

func wantEmpty(t *testing.T, dir string) {
	t.Helper()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("%s holds %v (%v), want nothing", dir, entries, err)
	}
}

// An updater from before it could hold the room says nothing about it, and one
// whose file system promises none says the same.
func TestCheckUndoRoomAsksForWhatIsNotHeld(t *testing.T) {
	dataDir := t.TempDir()
	need := func(word string) uint64 {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dataDir, undoRoomName), []byte(word), 0o600); err != nil {
			t.Fatal(err)
		}
		err := Product{Name: "widget"}.CheckUndoRoom(dataDir, "0.29.0", 1<<50)
		refused, ok := errors.AsType[*NoRoomError](err)
		if !ok {
			t.Fatalf("CheckUndoRoom = %v, want a refusal", err)
		}
		return refused.Need
	}
	word := func(held string) string {
		place, err := json.Marshal(dataDir)
		if err != nil {
			t.Fatal(err)
		}
		// Padded, as the word itself counts as data.
		return fmt.Sprintf("%-200s", `{"version":"0.29.0","copy":5000000,`+held+`"place":`+string(place)+`}`)
	}
	held := need(word(`"held":139217728,`))
	for name, less := range map[string]string{"nothing said": "", "too little": `"held":4999999,`} {
		if got := need(word(less)); got != held+5000000+wayBackRoom {
			t.Errorf("%s: it asks for %d, and with the room held for %d", name, got, held)
		}
	}
}

// What is held for the way back need not be freed.
func TestTheRoomToUndoCountsWhatIsNotHeld(t *testing.T) {
	dataDir, dir := t.TempDir(), t.TempDir()
	live, state := filepath.Join(dataDir, "db"), filepath.Join(dir, stateName)
	held, dataHeld := filepath.Join(dir, heldName), filepath.Join(dataDir, dataHeldName)
	if err := errors.Join(os.WriteFile(live, make([]byte, 5000), 0o600), os.Mkdir(state, 0o700),
		os.WriteFile(filepath.Join(state, "db"), make([]byte, 3000), 0o600),
		os.WriteFile(held, nil, 0o600), os.WriteFile(dataHeld, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	u := &Updater{Product: Product{Name: "widget"}, DataDir: dataDir}
	const all = 5000 + undoSlack + 3*entryRoom
	for _, step := range []struct {
		gone string
		want uint64
	}{{"", all}, {held, all + 3000 + wayBackRoom}, {dataHeld, all - entryRoom + 3000 + wayBackRoom + dataRoom}} {
		if step.gone != "" {
			if err := os.Remove(step.gone); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := u.roomToUndo(dir); err != nil || got != step.want {
			t.Errorf("without %q: roomToUndo = %d, %v; want %d", step.gone, got, err, step.want)
		}
	}
}

// A release that starts after a cut goes by the word. While that says the room is held, the
// room has to be there.
func TestTheHeldRoomGoesOnlyAfterTheWord(t *testing.T) {
	for name, blocked := range map[string]bool{"the word can be removed": false, "it cannot": true} {
		t.Run(name, func(t *testing.T) {
			dataDir, work := t.TempDir(), t.TempDir()
			word, held := filepath.Join(dataDir, undoRoomName), filepath.Join(work, heldName)
			err := errors.Join(os.WriteFile(word, []byte("{"), 0o600), os.WriteFile(held, nil, 0o600))
			if blocked {
				err = errors.Join(err, os.Remove(word), os.MkdirAll(filepath.Join(word, "in the way"), 0o700))
			}
			if err != nil {
				t.Fatal(err)
			}
			u := &Updater{Product: Product{Name: "widget"}, DataDir: dataDir, Log: slog.New(slog.DiscardHandler)}
			u.giveRoomBack(work)
			if exists(word) != blocked || exists(held) != blocked {
				t.Errorf("the word is there: %v, the room is held: %v; want %v for both", exists(word), exists(held), blocked)
			}
		})
	}
}

// Copying what stays into the prepared data fails halfway, as on a full disk.
// Those copies go, and the data that is live is as it was.
func TestAFailedSwapLeavesTheLiveDataAlone(t *testing.T) {
	dir := t.TempDir()
	live, prepared := filepath.Join(dir, "widget"), filepath.Join(dir, "prepared")
	write := func(path, content string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a-kept/one", "a-kept/two", "b-kept", "widget.db", RunLockName} {
		write(filepath.Join(live, filepath.FromSlash(name)), "live "+name)
	}
	write(filepath.Join(prepared, "widget.db"), "older")
	write(filepath.Join(prepared, "b-kept", "in the way"), "")
	u := &Updater{Product: Product{Name: "widget", KeepOnRollback: []string{"a-kept", "b-kept"}}, DataDir: live}

	before := contents(t, live)
	err := u.swapWhole(prepared)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("the entries are moved one by one here, and that has tests of its own")
	}
	if err == nil {
		t.Fatalf("swapWhole = %v, want the copy to fail", err)
	}
	if after := contents(t, live); !maps.Equal(before, after) {
		t.Errorf("the live data was %v and is %v", before, after)
	}
	if left := contents(t, prepared); !maps.Equal(left, map[string]string{"widget.db": "older"}) {
		t.Errorf("prepared holds %v, want the older data alone", left)
	}
}

func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	files, tree := map[string]string{}, os.DirFS(dir)
	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(tree, name)
		files[name] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
