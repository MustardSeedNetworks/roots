// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

// heldName is a file in the update's folder that holds the room to make the old
// data ready again, so that a release that fills the disk cannot take it. The
// folder and that copy are on the same disk, which need not be that of the data.
const heldName = "held-room"

// dataHeldName is a file in the data directory that holds dataRoom for the records
// going back writes there. The data can be on another disk than the updater's folder,
// and full. It is no part of the data: no copy takes it, and it goes with [undoRoomName].
const (
	dataHeldName = "update-held-room"
	dataRoom     = 4 << 20
)

// wayBackRoom is held beside the size of the data, for what else going back writes
// there: the old release's package unpacked beside the new one, for which 100 MB is
// ample today, the journal of a database that AfterRestore changes, and the records.
// What AfterRestore writes has no bound known here. It is said to the product there.
const wayBackRoom = 128 << 20

// undoSlack is for what is written before the next run copies the live data: the updater's
// records, and what the release that stays on saves until then.
const undoSlack = 16 << 20

// entryRoom is what a copied file takes at most beyond its bytes: the rest of its last
// block, and its place in the directory.
const entryRoom = 8 << 10

// roomToUndo is the room that has to be free for the undoing that dir is for: a copy of the
// live data, and what is not held of the room to go back with.
func (u *Updater) roomToUndo(dir string) (uint64, error) {
	live, err := stateSize(u.DataDir, u.Product.KeepOnRollback)
	if err != nil {
		return 0, err
	}
	need := live + undoSlack
	if err = filepath.WalkDir(u.DataDir, func(_ string, _ os.DirEntry, walkErr error) error {
		need += entryRoom
		return walkErr
	}); err != nil {
		return 0, err
	}
	if !exists(filepath.Join(u.DataDir, dataHeldName)) {
		need += dataRoom
	}
	if exists(filepath.Join(dir, heldName)) {
		return need, nil
	}
	if dir == u.rollbackDir() && u.BeforeForward != nil {
		need += live
	}
	var back uint64
	for _, name := range []string{stateName, currentName} {
		if !exists(filepath.Join(dir, name)) {
			continue
		}
		size, sizeErr := stateSize(filepath.Join(dir, name), nil)
		if sizeErr != nil {
			return 0, sizeErr
		}
		back = max(back, size)
	}
	return need + back + wayBackRoom, nil
}

// holdRoom holds the room to make size bytes of old data ready in work, and
// reports how much it holds. A full disk is a [NoRoomError]. A file system
// that promises no room is no reason against an update: nothing is held then.
func (u *Updater) holdRoom(ctx context.Context, work string, size uint64) (uint64, error) {
	root, err := opendir.Folder(work)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	return u.hold(ctx, root, heldName, size+wayBackRoom)
}

// holdDataRoom is holdRoom for the disk of the data.
func (u *Updater) holdDataRoom(ctx context.Context) error {
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	_, err = u.hold(ctx, data, dataHeldName, dataRoom)
	return err
}

func (u *Updater) hold(ctx context.Context, folder *os.Root, name string, want uint64) (uint64, error) {
	got, err := takeRoom(folder, name, want)
	if err == nil && got >= want {
		return want, nil
	}
	if removeErr := folder.Remove(name); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return 0, errors.Join(err, removeErr)
	}
	if diskFull(err) {
		free, freeErr := roomFor(u.log(), want, filepath.Clean(folder.Name()))
		if freeErr != nil {
			return 0, errors.Join(err, freeErr)
		}
		return 0, &NoRoomError{Place: filepath.Clean(folder.Name()), Need: want, Free: min(free, want)}
	}
	if err == nil {
		err = fmt.Errorf("%d of %d bytes were allocated", got, want)
	}
	u.log().WarnContext(ctx, "the room to undo the update cannot be held; if the new release fills the disk, "+
		"going back needs some to be freed first", "event", "update.room_not_held", "folder", filepath.Clean(folder.Name()), "error", err)
	return 0, nil
}

// takeRoom is reserve, except in tests of what does not need the room itself.
var takeRoom = reserve

// reserve makes a file of size bytes that the file system has allocated, and
// reports how many it really has.
func reserve(folder *os.Root, name string, size uint64) (got uint64, err error) {
	file, err := folder.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err = allocate(file, int64(min(size, maxNeed))); err != nil {
		return 0, &os.PathError{Op: "allocate", Path: file.Name(), Err: err}
	}
	return allocated(file)
}

// holdRoomAgain takes the room back that an undoing had let go of before it was cut
// short, together with what that one had made ready.
func (u *Updater) holdRoomAgain(ctx context.Context, log *slog.Logger, work string) error {
	if !exists(filepath.Join(u.DataDir, dataHeldName)) {
		if err := u.holdDataRoom(ctx); err != nil {
			log.WarnContext(ctx, "the room to undo the update cannot be held again", "event", "update.room_not_held", "error", err)
		}
	}
	state := filepath.Join(work, stateName)
	if exists(filepath.Join(work, heldName)) {
		return nil
	}
	if err := os.RemoveAll(state + preparedSuffix); err != nil {
		return err
	}
	size, err := stateSize(state, nil)
	if err != nil {
		return err
	}
	if _, err = u.holdRoom(ctx, work, size); err != nil {
		log.WarnContext(ctx, "the room to undo the update cannot be held again", "event", "update.room_not_held", "error", err)
	}
	return nil
}

// letDataRoomGo gives back the room on the disk of the data.
func (u *Updater) letDataRoomGo() error { return removeData(u.DataDir, dataHeldName) }

// giveRoomBack gives back all that is held for the update in work. Whatever goes wrong
// here is logged and stops nothing: the old release comes back first, and if that then
// has no room it says so itself. What is still held goes when the undoing ends.
func (u *Updater) giveRoomBack(work string) {
	told := u.tellNothingHeld(work)
	err := errors.Join(u.letDataRoomGo(), told)
	if told == nil {
		err = errors.Join(err, letRoomGo(work))
	}
	if err != nil {
		u.log().Warn("the room held to undo the update could not all be given back",
			"event", "update.room_not_given_back", "folder", work, "error", err)
	}
}

// tellNothingHeld tells a new release that starts after a cut that nothing is held any
// more. It would take the room for its own. Without the word it asks for no room, and may
// not start before the undoing has ended, so a word that cannot be changed is removed. If
// that fails too, the room must not go.
func (u *Updater) tellNothingHeld(work string) error {
	err := u.changeWord(work)
	if err == nil {
		return nil
	}
	if goneErr := removeData(u.DataDir, undoRoomName); goneErr != nil {
		return errors.Join(err, goneErr)
	}
	u.log().Warn("the word about the room to undo the update could not be changed and was removed",
		"event", "update.room_word_removed", "error", err)
	return nil
}

func (u *Updater) changeWord(work string) error {
	var word undoRoom
	found, err := readFile(u.DataDir, undoRoomName, &word)
	if err != nil {
		return err
	}
	if !found || word.Held == 0 {
		return nil
	}
	word.Held = 0
	write := func() error { return writeFile(u.DataDir, undoRoomName, word) }
	if err = write(); diskFull(err) && writeOutDeleted(u.DataDir) == nil {
		err = write() // what was held beside the data counts as free now
	}
	if diskFull(err) {
		// The word can only be written with what the update holds. After a cut in between
		// a release that starts could take that for its own, but the undoing gets on.
		if err = letRoomGo(work); err != nil {
			return err
		}
		counted := writeOutDeleted(work)
		if err = write(); err != nil {
			err = errors.Join(err, counted)
		}
	}
	if err == nil {
		u.step()
	}
	return err
}

// dropRoom gives back all that is held for an update that nothing undoes any more. The
// word goes first, and entirely: a full disk could refuse a new one.
func (u *Updater) dropRoom(work string) error {
	for _, name := range []string{undoRoomName, dataHeldName} {
		if err := removeData(u.DataDir, name); err != nil {
			return err
		}
	}
	u.step()
	return letRoomGo(work)
}

// letRoomGo gives back the room in the update's folder.
func letRoomGo(work string) error {
	if err := os.Remove(filepath.Join(work, heldName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
