// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
)

// Undoing an update takes two more copies of the data beside the one to go back
// to: the live data, which the new release may have changed and is kept, and one
// made ready to go live. Before the update the updater can only go by the size of
// the data then. How much bigger the new release makes it, only that knows. So the
// updater leaves word of what it holds, and the release refuses to change the data
// if that could not be undone. The updater puts the old one back, and tries the
// release again once there is room.
//
// Only the first start of the new release can say so. A package or a service manager
// may start one that has failed again, and that start can find the disk full because
// of the first. The update then failed: it would fail again with room. What the later
// one says is something else: the release still has to change its data, so it has never
// answered anyone, and nobody has worked with what it made of them.

// undoReserve is what has to stay free beside the copies: for the two packages
// that are downloaded, the release that is unpacked beside the old one, and the
// logs meanwhile. It is also what Seed's database leaves free on its disk.
const undoReserve = 256 << 20

const (
	// undoRoomName is written by the updater before it starts the new release.
	undoRoomName = "update-undo-room.json"
	// noRoomName is written by a release that refused, and read by the updater.
	noRoomName = "update-no-room.json"
	// noDataRoomName is the same if the disk of the data is short. The updater of a release
	// that knows only the other file would wait for room on the wrong disk and stop the
	// service every night. It does not see this one, and takes the update for failed.
	noDataRoomName = "update-no-data-room.json"
	// roomAskedName is written by the first start of a release that asks.
	roomAskedName = "update-room-asked.json"
)

// thisStart tells this start of the program from any other, also across a boot.
var thisStart = rand.Text()

type roomAsked struct {
	Start string `json:"start"`
}

type undoRoom struct {
	Version string `json:"version"`
	Place   string `json:"place"`
	Copy    uint64 `json:"copy"` // the size of the data to go back to
	// Held is the room the updater holds to make Copy ready again, if it could.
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
// in Place, the updater's own directory, or that of the data if it is on a disk of its
// own that is short.
type NoRoomError struct {
	Place      string
	Need, Free uint64

	onData bool   // Place is the directory of the data
	state  uint64 // how large the data was, for an update that was undone
}

// megabytes are what is needed, what is free, and what has to be freed at least.
func (e *NoRoomError) megabytes() (need, free, more uint64) {
	const megabyte = 1 << 20
	need, free = (e.Need+megabyte-1)/megabyte, e.Free/megabyte
	return need, free, max(need-min(need, free), 1)
}

func (e *NoRoomError) text() apierr.Text {
	need, free, more := e.megabytes()
	return textOf(textNoRoom, apierr.Values{"place": e.Place, "need": need, "free": free, "more": more})
}

func (e *NoRoomError) Error() string {
	need, free, more := e.megabytes()
	what := "copies of the data to go back to"
	if e.onData {
		what = "what the new release makes of the data"
	}
	return fmt.Sprintf("%s has %d MB free and this needs %d MB there, for %s: "+
		"free at least %d MB more", e.Place, free, need, what, more)
}

// CheckUndoRoom refuses, with a [NoRoomError], a change of the data that could not
// be undone. A release that starts calls it before it changes the format of its
// data, with its own version and how many more bytes the data may take, its own
// copies included. Outside an update it refuses nothing.
//
// A release may ask again with a better figure. One that goes by the refusal calls
// [RefuseForRoom] and ends without having changed anything. An error of another kind
// means that this cannot be told, and the change must not be made either.
//
// It also refuses if the disk of the data has no room for those bytes: the release would
// fail with a full disk then, and count as one that does not work.
//
// Only the service may ask: the first to ask is taken for the first start.
func (p Product) CheckUndoRoom(dataDir, running string, grows uint64) error {
	running = strings.TrimPrefix(running, "v")
	var held undoRoom
	found, err := readFile(dataDir, undoRoomName, &held)
	if err != nil || !found || held.Version != running {
		return err
	}
	notMarked := markAsked(dataDir)
	if notMarked != nil && !diskFull(notMarked) {
		return notMarked
	}
	size, err := stateSize(dataDir, p.KeepOnRollback)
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
	// The service may not be allowed to open the place, and does not have to.
	free, err := roomFor(slog.Default(), need, held.Place, dataDir)
	if err != nil {
		return err
	}
	if free < need {
		return &NoRoomError{Place: held.Place, Need: need, Free: free}
	}
	// On one disk that covers this. The data can be on another one.
	need = grows + undoReserve
	if free, err = roomFor(slog.Default(), need, dataDir); err != nil {
		return err
	}
	if free < need || notMarked != nil {
		return &NoRoomError{Place: dataDir, Need: need, Free: min(free, need-1), onData: true}
	}
	return errors.Join(removeData(dataDir, noRoomName), removeData(dataDir, noDataRoomName)) // what an earlier start said
}

// markAsked records this start as the one that asks for room, unless an earlier one of
// this update did. The mark is on the disk before the answer: a start that is cut off
// after it may have changed the data.
func markAsked(dataDir string) error {
	var asked roomAsked
	if found, err := readFile(dataDir, roomAskedName, &asked); err != nil || found {
		return err
	}
	raw, err := json.Marshal(roomAsked{Start: thisStart})
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(dataDir, roomAskedName), append(raw, '\n'), fileMode)
}

func removeData(dataDir, name string) error {
	data, err := OpenDataDir(dataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	if err = data.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// RefuseForRoom tells the updater that the release running does not change the data
// in dataDir because of refused, which [Product.CheckUndoRoom] gave. The updater
// puts the old release back at once and waits for the room. Without it, the release
// is one that failed, and so it is when an earlier start has asked for the room.
func RefuseForRoom(dataDir, running string, refused *NoRoomError) error {
	running = strings.TrimPrefix(running, "v")
	var asked roomAsked
	found, err := readFile(dataDir, roomAskedName, &asked)
	if err != nil {
		return err
	}
	if found && asked.Start != thisStart {
		return nil
	}
	name, other, said := noRoomName, noDataRoomName, noRoom{Version: running, Need: refused.Need}
	if refused.onData {
		name, other = other, name
	}
	// First, so that a cut leaves no refusal instead of one about the wrong disk.
	if err = removeData(dataDir, other); err != nil {
		return err
	}
	if err = writeFile(dataDir, name, said); !diskFull(err) {
		return err
	}
	// The updater held some for the records, and would let go of it next.
	if err = removeData(dataDir, dataHeldName); err != nil {
		return err
	}
	return writeFile(dataDir, name, said)
}

// offerUndoRoom leaves word for the release to, which is about to be started.
func (u *Updater) offerUndoRoom(work, to string, held uint64) error {
	size, err := stateSize(filepath.Join(work, stateName), nil)
	if err != nil {
		return err
	}
	return writeFile(u.DataDir, undoRoomName, undoRoom{Version: to, Place: u.place, Copy: size, Held: held})
}

// refusal is what the release version said, if it refused, and whether that is about the
// disk of the data.
func (u *Updater) refusal(version string) (said noRoom, onData, refused bool) {
	for _, name := range []string{noRoomName, noDataRoomName} {
		said = noRoom{}
		found, err := readFile(u.DataDir, name, &said)
		if err == nil && found && said.Version == version {
			said.Need = min(said.Need, maxNeed)
			return said, name == noDataRoomName, true
		}
	}
	return noRoom{}, false, false
}

// roomCause is why the update to version is undone: cause, or that the release
// refused. What it needs is then given as what has to be free before the update,
// when nothing in work is there yet. Its copy of the data does not become free: it
// goes live, and the data it replaces is kept.
func (u *Updater) roomCause(work, version string, cause error) error {
	said, onData, refused := u.refusal(version)
	if !refused {
		return cause
	}
	state, stateErr := stateSize(filepath.Join(work, stateName), nil)
	if onData {
		need := said.Need + dataRoom // held there since
		free, err := u.free(u.DataDir, need)
		if err = errors.Join(stateErr, err); err != nil {
			return errors.Join(cause, err)
		}
		if exists(filepath.Join(u.DataDir, dataHeldName)) {
			free += dataRoom
		}
		return &NoRoomError{Place: u.DataDir, Need: need, Free: min(free, need), state: state, onData: true}
	}
	used, usedErr := stateSize(work, nil)
	free, freeErr := u.free(u.place, said.Need+state)
	if err := errors.Join(stateErr, usedErr, freeErr); err != nil {
		return errors.Join(cause, err)
	}
	return &NoRoomError{Place: u.place, Need: said.Need + used, Free: free + used - state, state: state}
}

// waitsForRoomError is [ErrHeld] without its advice: an install on request is
// refused for the same reason.
type waitsForRoomError struct{ error }

func (e *waitsForRoomError) Is(target error) bool { return target == ErrHeld }

func (e *waitsForRoomError) Unwrap() error { return e.error }

// free is the room at place, of which want is needed.
func (u *Updater) free(place string, want uint64) (uint64, error) {
	if u.freeSpace != nil {
		return u.freeSpace(place)
	}
	return roomFor(u.log(), want, place)
}

// roomFor is what this process may still write at place. A figure below want can be out
// of date, so the file system is then asked again once it has written out what it has to
// ([writeOutDeleted]). That can take long, and is done in place, or if that may not be
// opened in one of others, which are nearly always on the same disk.
func roomFor(log *slog.Logger, want uint64, place string, others ...string) (uint64, error) {
	free, err := freeSpace(place)
	if err != nil || free >= want {
		return free, err
	}
	var failed error
	for _, dir := range append([]string{place}, others...) {
		if err = writeOutDeleted(dir); err == nil {
			return freeSpace(place)
		}
		failed = errors.Join(failed, err)
	}
	log.Warn("what was deleted a moment ago may not be counted as free yet",
		"event", "update.free_space_unsure", "place", place, "error", failed)
	return free, nil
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
	place, fixed := u.place, uint64(undoReserve+wayBackRoom)
	onData := undone.Cause == CauseNoDataRoom
	if onData {
		place, fixed = u.DataDir, undoReserve+dataRoom
	}
	need := max(min(undone.Room, 2*maxNeed), fixed)
	if undone.State > 0 && size > undone.State {
		need = fixed + uint64(float64(need-fixed)*(float64(size)/float64(undone.State)))
	}
	free, err := u.free(place, need)
	if err != nil {
		return err
	}
	if free < need {
		// The release says how much it grows. If that is wrong, this is the way past it.
		return fmt.Errorf("%w, or install the package by hand; then there is no automatic way back",
			&NoRoomError{Place: place, Need: need, Free: free, onData: onData})
	}
	return nil
}
