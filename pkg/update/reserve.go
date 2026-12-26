// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

// heldName is a file in the update's folder that holds the room to make the old
// data ready again, so that a release that fills the disk cannot take it. The
// folder and that copy are on the same disk, which need not be that of the data.
const heldName = "held-room"

// wayBackRoom is held beside the size of the data, for what else going back writes
// there: the old release's package unpacked beside the new one, for which 100 MB is
// ample today, the journal of a database that AfterRestore changes, and the records.
// What AfterRestore writes has no bound known here. It is said to the product there.
const wayBackRoom = 128 << 20

// holdRoom holds the room to make size bytes of old data ready in work, and
// reports how much it holds. A full disk is a [NoRoomError]. A file system
// that promises no room is no reason against an update: nothing is held then.
func (u *Updater) holdRoom(ctx context.Context, work string, size uint64) (uint64, error) {
	path, want := filepath.Join(work, heldName), size+wayBackRoom
	got, err := reserve(path, want)
	if err == nil && got >= want {
		return want, nil
	}
	if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return 0, errors.Join(err, removeErr)
	}
	if diskFull(err) {
		free, freeErr := u.free()
		if freeErr != nil {
			return 0, errors.Join(err, freeErr)
		}
		return 0, &NoRoomError{Place: u.place, Need: want, Free: min(free, want)}
	}
	if err == nil {
		err = fmt.Errorf("%d of %d bytes were allocated", got, want)
	}
	u.log().WarnContext(ctx, "the room to undo the update cannot be held; if the new release fills the disk, "+
		"going back needs some to be freed first", "event", "update.room_not_held", "folder", work, "error", err)
	return 0, nil
}

// reserve makes a file of size bytes that the file system has allocated, and
// reports how many it really has.
func reserve(path string, size uint64) (got uint64, err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err = allocate(file, int64(min(size, maxNeed))); err != nil {
		return 0, &os.PathError{Op: "allocate", Path: path, Err: err}
	}
	return allocated(file)
}

// holdRoomAgain takes the room back that an undoing had let go of before it was cut
// short, together with what that one had made ready.
func (u *Updater) holdRoomAgain(ctx context.Context, log *slog.Logger, work string) error {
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

// letRoomGo gives the held room back.
func letRoomGo(work string) error {
	if err := os.Remove(filepath.Join(work, heldName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
