// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// An updater that is ended while it has the service stopped leaves it down. The record of an
// update has the next run start it. A rollback that has not begun to change anything has
// none, and such a service looks like one that an administrator has stopped. So the updater
// notes that it stops the service, and a later run finds the note.

// stoppedName is that note, in the updater's private directory.
const stoppedName = "stopped.json"

type stoppedNote struct {
	// Began is when the updater began to stop the service, and tells one note from another.
	Began time.Time `json:"began"`
	// At is from when on somebody else's use of the data counts.
	At time.Time `json:"at"`
}

// errLeftStopped is the outcome of starting such a service.
var errLeftStopped = errors.New("the updater was ended while it had the service stopped, and nothing was changed; the service is started again")

// noteStop is on the disk before the service is stopped. Without it, on a full disk, the
// service is stopped all the same.
func (u *Updater) noteStop(ctx context.Context) {
	began := time.Now().UTC()
	private, err := u.ownRunningDir()
	if err == nil {
		err = private.Close()
	}
	if err != nil {
		u.stopNotNoted(ctx, err)
	} else if u.noteStopAgain(ctx, began) {
		u.stopNoted = began
	}
}

// noteStopAgain is for once the service is down, or a start of it has failed. Until then it
// can write to its lock itself, which must not look like somebody else's use of the data.
func (u *Updater) noteStopAgain(ctx context.Context, began time.Time) bool {
	err := writePrivate(u.stoppedNote(), stoppedNote{Began: began, At: time.Now().UTC()})
	if err != nil {
		u.stopNotNoted(ctx, err)
	}
	return err == nil
}

func (u *Updater) stopNotNoted(ctx context.Context, why error) {
	u.log().WarnContext(ctx, "if this run is ended while the service is stopped, the next one may not start it",
		"event", "update.stop_not_noted", "error", why)
}

func (u *Updater) stoppedNote() string { return filepath.Join(u.runningDir(), stoppedName) }

func (u *Updater) readStopNote() (note stoppedNote, err error) {
	err = readPrivate(u.runningDir(), stoppedName, u.DataDirTrust, &note)
	return note, err
}

// forgetStop takes the note away. No later run looks at the service without it, so one that
// the stop has disabled gets its start type back first. If that fails the note stays for
// the next run. On data of two versions the run that settles those does it.
func (u *Updater) forgetStop(ctx context.Context) {
	if h, ok := u.systemMethod().(holder); ok && !u.mixed() {
		if err := h.release(ctx); err != nil {
			u.log().ErrorContext(ctx, "the service may still be disabled", "event", "update.release_failed", "error", err)
			return
		}
	}
	if err := ignoreMissing(os.Remove(u.stoppedNote())); err != nil {
		u.log().WarnContext(ctx, "the note that the updater had stopped the service could not be removed",
			"event", "update.stop_note_kept", "error", err)
	}
}

// downOnPurpose is whether somebody else has stopped the service. It is stopped again then if
// the update or the rollback is undone. One that an earlier run of the updater has stopped is
// not that, and still down if this run could not start it at its beginning. Whatever has taken
// the instance lock since counts as somebody else, also a backup, a restore, a setup or a
// support bundle. So does a note that cannot be read.
func (u *Updater) downOnPurpose(ctx context.Context) (bool, error) {
	down, err := u.Method.Down(ctx)
	if err != nil || !down {
		return false, err
	}
	if u.leftToStart() {
		return false, nil
	}
	note, err := u.readStopNote()
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	used, heldErr := u.lastHeld()
	if err = errors.Join(err, heldErr); err != nil {
		u.log().WarnContext(ctx, "whether the updater had stopped the service is not known, so it stays stopped",
			"event", "update.left_stopped_unknown", "error", err)
		return true, nil
	}
	return used.After(note.At), nil
}

// startLeftStopped starts a service that an updater which was ended had stopped, and reports
// whether it did. An update that is unfinished or has lost its record, and
// [Updater.clearDisposable], see to their service themselves. Nothing is started
// if the service runs, is disabled, or was used since: then somebody else has stopped it.
// Nor is anything while another program replaces the installed one.
// The caller holds the updater's own lock.
func (u *Updater) startLeftStopped(ctx context.Context) (bool, error) {
	note, err := u.readStopNote()
	if errors.Is(err, fs.ErrNotExist) || u.unfinished() || u.leftToStart() || u.mixed() || len(u.withoutRecord()) > 0 {
		return false, nil
	}
	if err != nil {
		u.forgetStop(ctx)
		return false, err
	}
	used, err := u.lastHeld()
	if err != nil {
		return false, err
	}
	down, err := u.Method.Down(ctx)
	if err != nil && !errors.Is(err, ErrServiceDisabled) {
		return false, err
	}
	held := false
	if h, ok := u.systemMethod().(holder); ok {
		if held, err = h.heldOff(); err != nil {
			return false, err
		}
	}
	if !down && !held || used.After(note.At) {
		u.forgetStop(ctx)
		return false, nil
	}
	if u.programReplaced() {
		return false, nil // the next run is made of the one that is installed now
	}
	// With the mark of an undoing that had not begun to replace the data it would refuse.
	if err = u.unmarkLive(); err != nil {
		return false, err
	}
	if err = u.startStopped(ctx); err != nil {
		u.noteStopAgain(ctx, note.Began)
		return false, says(
			fmt.Errorf("start the service, which an updater that was ended had stopped: %w", err), textNotStarted, nil)
	}
	u.log().WarnContext(ctx, errLeftStopped.Error(), "event", "update.left_stopped", "since", note.At)
	u.forgetStop(ctx)
	return true, nil
}

// startLeftStopped is [Updater.startLeftStopped] for a run that installs nothing.
func (c CLI) startLeftStopped(ctx context.Context) error {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return err
	}
	u.LockDir = c.LockDir
	if !exists(u.stoppedNote()) || u.leftToStart() {
		return nil
	}
	u, err = c.build(ctx, DefaultSource)
	if err != nil {
		return err
	}
	if err = u.findPlace(); err != nil {
		return err
	}
	ended, err := u.holdRunning()
	if errors.Is(err, ErrUpdateRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer ended()
	started, err := u.startLeftStopped(context.WithoutCancel(ctx))
	if err != nil || !started {
		return err
	}
	if _, err = fmt.Fprintln(c.Out, errLeftStopped); err != nil {
		return err
	}
	return SaveStatus(c.DataDir, StatusFor(time.Now(), c.Running, "", errLeftStopped))
}

// stop stops the service for the rest of the run.
func (u *Updater) stop(ctx context.Context) error {
	u.stopped = true
	if h, ok := u.systemMethod().(holder); ok {
		h.say(func(line string) { u.log().InfoContext(ctx, line, "event", "update.stop_waits") })
	}
	if !u.down {
		u.noteStop(ctx)
	}
	if err := u.Method.Stop(ctx); err != nil {
		return err
	}
	if !u.stopNoted.IsZero() {
		u.noteStopAgain(ctx, u.stopNoted)
	}
	return nil
}

// startAgain starts the service of a run that has changed nothing, unless it was
// stopped before.
func (u *Updater) startAgain(ctx context.Context) error {
	if u.down {
		return nil
	}
	return u.Method.Start(ctx)
}

// startNowOrLater is startAgain for a rollback, which has no folder of its own that
// makes the next run start the service. Nothing is started on mixed data.
func (u *Updater) startNowOrLater(ctx context.Context) error {
	if u.mixed() {
		return nil
	}
	err := u.startAgain(ctx)
	if err == nil {
		return nil
	}
	return u.startLater(says(fmt.Errorf("start the service: %w", err), textNotStarted, nil))
}

// startLater has the next run start the service, which err kept this one from, unless it
// was stopped before.
func (u *Updater) startLater(err error) error {
	if u.down || u.mixed() {
		return err
	}
	_, markErr := u.stagingDir(attempt{Restart: true})
	return errors.Join(err, markErr)
}

// errMayStart is a service that was down before an undoing and may not stay so.
var errMayStart = errors.New("the service may still be started by Windows after its last failure. Stop it again if it runs")

// stopAgain ends an undoing: a service that was down before stays down. The release
// that is back had to start to show that it runs. What it returns changes nothing about
// the undoing, and is for the status. It goes first there: the cause can be too long.
func (u *Updater) stopAgain(ctx context.Context, log *slog.Logger) error {
	if !u.down {
		return nil
	}
	stop := u.Method.Stop
	if h, ok := u.systemMethod().(holder); ok {
		before := h.say(func(line string) {
			log.InfoContext(ctx, line, "event", "update.stop_waits")
			sayWaiting(ctx, log, u.DataDir, says(fmt.Errorf("the release from before is back, and the service stays stopped, as it was. %w"+
				". To run the service, start it after that", errors.New(line)), textStartLater, nil))
		})
		defer func() { h.say(before) }()
		stop = h.stopForGood
	}
	if err := stop(ctx); err != nil {
		log.WarnContext(ctx, "the service was stopped before, and may not stay stopped now",
			"event", "update.stop_failed", "error", err)
		if errors.Is(err, errMayStart) {
			return err
		}
		return says(fmt.Errorf("the service was stopped before, and could not be stopped again: %w", err), textNotStopped, nil)
	}
	log.InfoContext(ctx, "the service was stopped before, and is stopped again", "event", "update.stopped_again")
	return nil
}

// loadAgain ends every run that stopped the service, or found it stopped by one
// that was cut off. Where stopping takes the service away from the service
// manager, a run that failed before it started one would leave it unknown there
// until the next boot. Starting it is what that boot would do.
//
// A service that the update has disabled may start again as well. On data of two
// versions it may not, and the next run that settles those starts it.
func (u *Updater) loadAgain(ctx context.Context, log *slog.Logger) {
	if h, ok := u.systemMethod().(holder); ok && u.stopped && !u.mixed() {
		if err := h.release(ctx); err != nil {
			log.ErrorContext(ctx, "the service may still be disabled", "event", "update.release_failed", "error", err)
		}
	}
	method, ok := u.systemMethod().(interface{ load(context.Context) error })
	if !ok || !u.stopped || u.down {
		return
	}
	if err := method.load(context.WithoutCancel(ctx)); err != nil {
		log.ErrorContext(ctx, "the service could not be loaded again", "event", "update.load_failed", "error", err)
	}
}
