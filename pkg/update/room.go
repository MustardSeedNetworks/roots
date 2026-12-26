// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Undoing an update takes two more copies of the data beside the one to go back
// to: the live data, which the new release may have changed and is kept, and one
// made ready to go live. Before the update the updater can only go by the size of
// the data then. How much bigger the new release makes it, only that knows. So the
// updater leaves word of what it holds, and the release refuses to change the data
// if that could not be undone. The updater puts the old one back, and tries the
// release again once there is room.

// undoReserve is what has to stay free beside the copies: for the two packages
// that are downloaded, the release that is unpacked beside the old one, and the
// logs meanwhile. It is also what Seed's database leaves free on its disk.
const undoReserve = 256 << 20

const (
	// undoRoomName is written by the updater before it starts the new release.
	undoRoomName = "update-undo-room.json"
	// noRoomName is written by a release that refused, and read by the updater.
	noRoomName = "update-no-room.json"
)

type undoRoom struct {
	Version string `json:"version"`
	Place   string `json:"place"`
	Copy    uint64 `json:"copy"` // the size of the data to go back to
	// Held is the room the updater holds to make Copy ready again. One that holds
	// none, or is from before it could, says nothing.
	Held uint64 `json:"held,omitempty"`
}

type noRoom struct {
	Version string `json:"version"`
	Need    uint64 `json:"need"`
}

// maxNeed is more than any disk has. The service writes what it needs, so the
// figure is not trusted to add up.
const maxNeed = 1 << 60

// NoRoomError refuses an update that could not be undone. Need and Free are bytes
// in Place, the updater's own directory.
type NoRoomError struct {
	Place      string
	Need, Free uint64

	state uint64 // how large the data was, for an update that was undone
}

func (e *NoRoomError) Error() string {
	const megabyte = 1 << 20
	need, free := (e.Need+megabyte-1)/megabyte, e.Free/megabyte
	return fmt.Sprintf("%s has %d MB free and this needs %d MB there, for copies of the data to go back to: "+
		"free at least %d MB more", e.Place, free, need, need-free)
}

// CheckUndoRoom refuses, with a [NoRoomError], a change of the data that could not
// be undone. A release that starts calls it before it changes the format of its
// data, with its own version and how many more bytes the data may take, its own
// copies included. Outside an update it refuses nothing.
//
// It writes nothing, so a release may ask again with a better figure. One that goes
// by the refusal calls [RefuseForRoom] and ends without having changed anything. An
// error of another kind means that this cannot be told, and the change must not be
// made either.
func (p Product) CheckUndoRoom(dataDir, running string, grows uint64) error {
	running = strings.TrimPrefix(running, "v")
	var held undoRoom
	found, err := readFile(dataDir, undoRoomName, &held)
	if err != nil || !found || held.Version != running {
		return err
	}
	size, err := stateSize(dataDir, p.KeepOnRollback)
	if err != nil {
		return err
	}
	free, err := freeSpace(held.Place)
	if err != nil {
		return err
	}
	// The place is nearly always on the disk of the data, which grows first. On
	// another one this asks for that much too much.
	grows = min(grows, maxNeed)
	need := size + 2*grows + undoReserve
	if held.Held < held.Copy {
		need += held.Copy + wayBackRoom
	}
	if free >= need {
		return nil
	}
	return &NoRoomError{Place: held.Place, Need: need, Free: free}
}

// RefuseForRoom tells the updater that the release running does not change the data
// in dataDir because of refused, which [Product.CheckUndoRoom] gave. The updater
// puts the old release back at once and waits for the room. Without it, the release
// is one that failed.
func RefuseForRoom(dataDir, running string, refused *NoRoomError) error {
	return writeFile(dataDir, noRoomName, noRoom{Version: strings.TrimPrefix(running, "v"), Need: refused.Need})
}

// offerUndoRoom leaves word for the release to, which is about to be started.
func (u *Updater) offerUndoRoom(work, to string, held uint64) error {
	size, err := stateSize(filepath.Join(work, stateName), nil)
	if err != nil {
		return err
	}
	return writeFile(u.DataDir, undoRoomName, undoRoom{Version: to, Place: u.place, Copy: size, Held: held})
}

// refusedForRoom is what the release version needs to be undone, if it refused.
func (u *Updater) refusedForRoom(version string) (need uint64, refused bool) {
	var said noRoom
	found, err := readFile(u.DataDir, noRoomName, &said)
	return min(said.Need, maxNeed), err == nil && found && said.Version == version
}

// roomCause is why the update to version is undone: cause, or that the release
// refused. What it needs is then given as what has to be free before the update,
// when nothing in work is there yet.
func (u *Updater) roomCause(work, version string, cause error) error {
	need, refused := u.refusedForRoom(version)
	if !refused {
		return cause
	}
	state, stateErr := stateSize(filepath.Join(work, stateName), nil)
	used, usedErr := stateSize(work, nil)
	free, freeErr := u.free()
	if err := errors.Join(stateErr, usedErr, freeErr); err != nil {
		return errors.Join(cause, err)
	}
	return &NoRoomError{Place: u.place, Need: need + used, Free: free + used, state: state}
}

// waitsForRoomError is [ErrHeld] without its advice: an install on request is
// refused for the same reason.
type waitsForRoomError struct{ error }

func (e *waitsForRoomError) Is(target error) bool { return target == ErrHeld }

func (e *waitsForRoomError) Unwrap() error { return e.error }

// free is the room at the updater's place.
func (u *Updater) free() (uint64, error) {
	if u.freeSpace != nil {
		return u.freeSpace(u.place)
	}
	return freeSpace(u.place)
}

// checkUndoneRoom refuses a release that was undone for want of room while there
// still is not enough. What it needed grows with the data.
func (u *Updater) checkUndoneRoom(version string) error {
	undone, found := u.undone()
	if !found || undone.Version != version || !undone.waitsForRoom() {
		return nil
	}
	size, err := stateSize(u.DataDir, u.Product.KeepOnRollback)
	if err != nil {
		return err
	}
	free, err := u.free()
	if err != nil {
		return err
	}
	const fixed = undoReserve + wayBackRoom
	need := max(min(undone.Room, 2*maxNeed), fixed)
	if undone.State > 0 && size > undone.State {
		need = fixed + uint64(float64(need-fixed)*(float64(size)/float64(undone.State)))
	}
	if free < need {
		// The release says how much it grows. If that is wrong, this is the way past it.
		return fmt.Errorf("%w, or install the package by hand; then there is no automatic way back",
			&NoRoomError{Place: u.place, Need: need, Free: free})
	}
	return nil
}
