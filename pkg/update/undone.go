// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/regularfile"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
)

// An automatic run would try a release that failed here again every night: a copy
// of all the data, the service down twice, and the same end. So a release whose
// update was undone is held, as one that an administrator rolled back is. A newer
// one is installed, and so is this one on request. If the machine may be at fault,
// a full disk say, an automatic run tries it once more after holdTime.
//
// The verb goes by its own record, in the rollback directory, which only it can
// write. An update that is undone leaves a rollback point there as it is, and one
// that succeeds replaces the directory, which ends the hold.

// UndoneName is the daemon-readable copy of the record, for the UI. The verb
// writes it; nothing privileged reads it.
const UndoneName = "update-undone.json"

// undoneFile is the record's name in the rollback directory.
const undoneFile = "undone.json"

// begunFile is the name beside it of the record of an update that stopped the
// service. One that ends by itself removes or outdates it, so what a later update
// to the same release finds was cut off.
const begunFile = "begun.json"

type begunUpdate struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
}

// holdTime is how long a release is held that need not be at fault, and how close
// together two updates have to be cut off to count as in a row.
const holdTime = 7 * 24 * time.Hour

// maxReason bounds the reason in the record, in bytes, so that the file stays
// under what is read of one however JSON has to write it.
const maxReason = 600

// UndoneUpdate is a release whose update failed here and was undone.
type UndoneUpdate struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	// Reason is why it failed, in the updater's words.
	Reason string `json:"reason"`
	// Cause is the same as a value to go by.
	Cause Cause `json:"cause"`
	// Until is when automatic runs may try the release once more. It is zero for one
	// that did not get done with its start: that waits for a newer release. It is
	// also zero while Room says what the release waits for.
	Until time.Time `json:"until,omitzero"`
	// Room is how many bytes had to be free for the update, for [CauseNoRoom] and
	// [CauseNoDataRoom]. An
	// automatic run tries the release again once there are, and more if the data has
	// grown.
	Room uint64 `json:"room,omitzero"`
	// RoomPlace is the directory of the data if Room is for its disk, as [LoadUndoneUpdate]
	// was given it.
	RoomPlace string `json:"-"`
}

// Held reports whether automatic runs leave the release alone at now. Once they do
// not, the next one tries it. One that waits for room is held until a run finds
// enough.
func (u UndoneUpdate) Held(now time.Time) bool { return u.Until.IsZero() || now.Before(u.Until) }

// undoneRecord is an [UndoneUpdate] as it is kept.
type undoneRecord struct {
	UndoneUpdate

	// Capped is the end of a hold whose Until is further off than one can last: the
	// clock was ahead when that was written, or is behind now, as on a machine that
	// has none of its own and has just started. Until counts again once it is within
	// reach.
	Capped time.Time `json:"capped,omitzero"`
	// State is how large the data was when Room was found.
	State uint64 `json:"state,omitzero"`
}

// waitsForRoom reports a hold that ends when there is room. An attempt that starts
// after that is held for a time, like any other that is tried again.
func (r undoneRecord) waitsForRoom() bool {
	return (r.Cause == CauseNoRoom || r.Cause == CauseNoDataRoom) && r.Until.IsZero()
}

// seen is the record as it has to be kept once it was read at now.
func (r undoneRecord) seen(now time.Time) undoneRecord {
	limit := now.Add(holdTime)
	switch {
	case !r.Until.After(limit):
		r.Capped = time.Time{}
	case r.Capped.IsZero() || r.Capped.After(limit):
		r.Capped = limit
	}
	return r
}

// shown is the undone update with the end of the hold that counts at now.
func (r undoneRecord) shown(now time.Time) UndoneUpdate {
	if r = r.seen(now); !r.Capped.IsZero() {
		r.Until = r.Capped
	}
	return r.UndoneUpdate
}

// LoadUndoneUpdate reads what the UI may say about a release whose update was
// undone. [UndoneUpdate.Held] says whether automatic runs leave it alone, and Until
// for how long. found is false when there is none, and once running, the version
// that asks, is that release or a later one.
func LoadUndoneUpdate(dataDir, running string) (undone UndoneUpdate, found bool, err error) {
	var record undoneRecord
	found, err = readFile(dataDir, UndoneName, &record)
	if err != nil || !found || !Newer(record.Version, running) {
		return UndoneUpdate{}, false, err
	}
	undone = record.shown(time.Now())
	if undone.Cause == CauseNoDataRoom {
		undone.RoomPlace = dataDir
	}
	return undone, true, nil
}

// undone is the release whose update was undone, if there is one.
func (u *Updater) undone() (undone undoneRecord, found bool) {
	return undone, u.readRecord(undoneFile, &undone) == nil
}

// readRecord decodes a record that only this process's user, or on Windows an
// administrator, can have written.
func (u *Updater) readRecord(name string, v any) error {
	root, err := openPrivateDir(u.rollbackDir(), u.DataDirTrust)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := regularfile.Open(root, name)
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err == nil {
		err = checkOwnFile(info, os.Geteuid())
	}
	if err != nil {
		return err
	}
	data, err := regularfile.ReadAll(file, maxFileBytes)
	if err != nil {
		return err
	}
	return decodeStrict(data, file.Name(), v)
}

// asideUnusable sets a record aside that is there and cannot be gone by, and logs it.
func (u *Updater) asideUnusable(ctx context.Context, name string, err error) {
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return
	}
	var aside string
	if root, openErr := openPrivateDir(u.rollbackDir(), u.DataDirTrust); openErr == nil {
		var asideErr error
		aside, asideErr = fileformat.SetAside(root, name)
		err = errors.Join(err, asideErr, root.Close())
	}
	u.log().WarnContext(ctx, "the record of an earlier update is ignored", "event", "update.record_ignored",
		"record", name, "kept_as", aside, "error", err)
}

// notItsFault reports an update that ended before its release was on.
func notItsFault(cause error) bool {
	return errors.Is(cause, errEarlierUndone) || errors.Is(cause, errUpdateCutShort) && causeOf(cause) == CauseCutShort
}

// holdUndone records that the update to version failed with cause. It comes before
// the update is undone, so that a power cut meanwhile does not lose the cause: the
// run that then finishes the undoing no longer knows it. That the update began is
// of no use from then on.
func (u *Updater) holdUndone(ctx context.Context, version string, cause error) error {
	if notItsFault(cause) {
		return nil // the record that it began stays, so begin holds it if this happens again
	}
	defer u.forget(ctx, begunFile)
	var before undoneRecord
	err := u.readRecord(undoneFile, &before)
	if err == nil && before.Version == version && errors.Is(cause, errUpdateCutShort) {
		return nil
	}
	u.asideUnusable(ctx, undoneFile, err)
	reason, now, why := cause.Error(), time.Now().UTC(), causeOf(cause)
	undone := undoneRecord{UndoneUpdate: UndoneUpdate{
		Version: version, At: now, Reason: strings.ToValidUTF8(reason[:min(len(reason), maxReason)], ""), Cause: why,
	}}
	refused, forRoom := errors.AsType[*NoRoomError](cause)
	switch {
	case forRoom:
		undone.Room, undone.State = refused.Need, refused.state
	case why != CauseStartLimit && why != CauseStartSilent:
		undone.Until = now.Add(holdTime)
	}
	if err = u.record(undoneFile, undone); err != nil {
		return err
	}
	u.step()
	return nil
}

// begin records that the update to version is about to stop the service, and
// returns what takes that back if it ends before anything was replaced.
//
// A power cut is no fault of the release. But whatever cuts off two updates to it in
// a row may do so every night, so the second one is held from its start: a run that
// is cut off cannot do that any more. One that seems to lie ahead counts too: a
// machine without a clock of its own starts with an earlier time. For the same
// reason a release that is tried again after its hold is held once more from here
// on.
func (u *Updater) begin(ctx context.Context, version string) (takeBack func()) {
	now := time.Now().UTC()
	var held undoneRecord
	err := u.readRecord(undoneFile, &held)
	u.asideUnusable(ctx, undoneFile, err)
	wasHeld := err == nil
	again := wasHeld && held.Version == version
	if again && !held.waitsForRoom() && held.shown(now).Held(now) {
		return func() {}
	}
	var before begunUpdate
	err = u.readRecord(begunFile, &before)
	u.asideUnusable(ctx, begunFile, err)
	switch {
	case again:
		renewed := held
		renewed.Until, renewed.Capped = now.Add(holdTime), time.Time{}
		err = u.record(undoneFile, renewed)
		u.tellUndone(ctx)
	case err == nil && before.Version == version && now.Sub(before.At) < holdTime:
		err = u.holdUndone(ctx, version, &undoneError{error: errors.New("it was cut short twice in a row"), cause: CauseCutShort})
		u.tellUndone(ctx)
	default:
		err = u.record(begunFile, begunUpdate{Version: version, At: now})
	}
	if err != nil {
		u.log().WarnContext(ctx, "an automatic run may try this release again", "event", "update.undone_not_held", "error", err)
	}
	return func() {
		u.forget(ctx, begunFile)
		if now, found := u.undone(); found && now.Version == version {
			u.step()
			if !wasHeld {
				u.forget(ctx, undoneFile)
			} else if err = u.record(undoneFile, held); err != nil {
				u.log().WarnContext(ctx, "an earlier hold was not put back",
					"event", "update.undone_not_held", "version", held.Version, "error", err)
			}
		}
		u.tellUndone(ctx)
	}
}

func (u *Updater) begun() (before begunUpdate, found bool) {
	return before, u.readRecord(begunFile, &before) == nil
}

// record writes v under name in the rollback directory.
func (u *Updater) record(name string, v any) error {
	dir := u.rollbackDir()
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		if err = makePrivateDir(dir, u.DataDirTrust); err != nil {
			return err
		}
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	root, err := openPrivateDir(dir, u.DataDirTrust)
	if err != nil {
		return err
	}
	return errors.Join(atomicfile.WriteFileIn(root, name, append(data, '\n'), 0o600), root.Close())
}

// keepUnread moves the records that were set aside from the last rollback point to work,
// which takes its place.
func (u *Updater) keepUnread(work string) error {
	entries, err := os.ReadDir(u.rollbackDir())
	if err != nil {
		return ignoreMissing(err)
	}
	for _, entry := range entries {
		if !strings.Contains(entry.Name(), fileformat.UnreadMark) {
			continue
		}
		if err = rename(filepath.Join(u.rollbackDir(), entry.Name()), filepath.Join(work, entry.Name())); err != nil {
			return err
		}
		u.step()
	}
	return nil
}

// undoing is cause with its [Cause]. A run that only finishes the undoing does not
// know that, but it is on record.
func (u *Updater) undoing(version string, cause error) error {
	why := causeOf(cause)
	if undone, found := u.undone(); found && undone.Version == version && errors.Is(cause, errUpdateCutShort) {
		why = undone.Cause
	}
	return &undoneError{error: cause, cause: why}
}

// cutOff is outcome, of an update to version that was cut off, with its [Cause].
func (u *Updater) cutOff(version string, outcome error) error {
	why := CauseCutShort
	if undone, found := u.undone(); found && undone.Version == version {
		why = undone.Cause
	}
	return &undoneError{error: outcome, cause: why}
}

// forget removes records from the rollback directory.
func (u *Updater) forget(ctx context.Context, records ...string) {
	dir := u.rollbackDir()
	root, err := openPrivateDir(dir, u.DataDirTrust)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err == nil {
		for _, name := range records {
			if gone := root.Remove(name); !errors.Is(gone, fs.ErrNotExist) {
				err = errors.Join(err, gone)
			}
		}
		err = errors.Join(err, root.Close())
	}
	if err != nil {
		u.log().WarnContext(ctx, "an earlier update is still on record as undone", "event", "update.undone_kept", "error", err)
		return
	}
	_ = os.Remove(dir) // it stays if a rollback point is in it
}

// forgetPassed ends the hold of a release that someone installed by hand, or a
// later one than it. If running is rolled back, that has a hold of its own.
func (u *Updater) forgetPassed(ctx context.Context, running string) {
	passed := func(version string) bool { return running == version || Newer(running, version) }
	if before, found := u.begun(); found && passed(before.Version) {
		u.forget(ctx, begunFile)
	}
	if undone, found := u.undone(); found && passed(undone.Version) {
		u.forget(ctx, undoneFile)
		u.tellUndone(ctx)
	}
}

// showUndone brings the daemon's copy in line with the record, once the data
// directory is the one that stays: it may be of an earlier time.
func (u *Updater) showUndone() error {
	if undone, found := u.undone(); found {
		return writeFile(u.DataDir, UndoneName, undone)
	}
	return u.dropShown(UndoneName, UndoneLogName)
}

// dropShown removes files that are there for the UI, or whatever has their names.
func (u *Updater) dropShown(names ...string) error {
	root, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range names {
		if err = root.RemoveAll(name); err != nil {
			return err
		}
	}
	return nil
}

// tellUndone is showUndone where a failure changes nothing about the outcome.
func (u *Updater) tellUndone(ctx context.Context) {
	if err := u.showUndone(); err != nil {
		u.log().WarnContext(ctx, "the page may not show which update was undone", "event", "update.undone_not_shown", "error", err)
	}
}

// checkHold refuses an automatic install of the release an administrator rolled
// back, and of the one whose update was undone while that is held. The page then
// shows what is on record, whatever became of its copy.
func (u *Updater) checkHold(ctx context.Context, to string) error {
	held, err := u.held()
	if err != nil {
		u.tellUndone(ctx)
		return fmt.Errorf("%w: every release is, since the record of the one that was rolled back cannot be read: %w", ErrHeld, err)
	}
	if held == to {
		u.tellUndone(ctx)
		return fmt.Errorf("%w: %s", ErrHeld, to)
	}
	now := time.Now().UTC()
	record, found := u.undone()
	undone := record.shown(now)
	if !found || undone.Version != to || !undone.Held(now) {
		return nil
	}
	if record.waitsForRoom() {
		err := u.checkUndoneRoom(to)
		if err != nil {
			u.tellUndone(ctx)
			err = &waitsForRoomError{fmt.Errorf("%s was undone on %s and waits for room: %w", to, undone.At.Format(time.DateOnly), err)}
		}
		return err
	}
	if seen := record.seen(now); seen != record {
		if err := u.record(undoneFile, seen); err != nil {
			u.log().WarnContext(ctx, "the hold may last too long", "event", "update.hold_not_capped", "error", err)
		}
	}
	u.tellUndone(ctx)
	then := "it waits for a newer release"
	if !undone.Until.IsZero() {
		then = "it is tried again after " + undone.Until.Format(time.DateOnly)
	}
	return fmt.Errorf("%w: %s, whose update was undone on %s; %s", ErrHeld, to, undone.At.Format(time.DateOnly), then)
}
