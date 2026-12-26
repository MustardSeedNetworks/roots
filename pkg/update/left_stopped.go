// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	At time.Time `json:"at"`
}

// errLeftStopped is the outcome of starting such a service.
var errLeftStopped = errors.New("the updater was ended while it had the service stopped, and nothing was changed; the service is started again")

// noteStop is on the disk before the service is stopped. Without it, on a full disk, the
// service is stopped all the same.
func (u *Updater) noteStop(ctx context.Context) {
	private, err := u.ownRunningDir()
	if err == nil {
		err = errors.Join(private.Close(), writePrivate(u.stoppedNote(), stoppedNote{At: time.Now().UTC()}))
	}
	if err != nil {
		u.log().WarnContext(ctx, "if this run is ended while the service is stopped, the next one may not start it",
			"event", "update.stop_not_noted", "error", err)
		return
	}
	u.stopNoted = true
}

func (u *Updater) stoppedNote() string { return filepath.Join(u.runningDir(), stoppedName) }

func (u *Updater) forgetStop(ctx context.Context) {
	if err := ignoreMissing(os.Remove(u.stoppedNote())); err != nil {
		u.log().WarnContext(ctx, "the note that the updater had stopped the service could not be removed",
			"event", "update.stop_note_kept", "error", err)
	}
}

// startLeftStopped starts a service that an updater which was ended had stopped, and reports
// whether it did. An update that is unfinished or has lost its record, and
// [Updater.clearDisposable], see to their service themselves. Nothing is started
// if the service runs, is disabled, or was used since: then somebody else has stopped it.
// The caller holds the updater's own lock.
func (u *Updater) startLeftStopped(ctx context.Context) (bool, error) {
	var note stoppedNote
	err := readPrivate(u.runningDir(), stoppedName, u.DataDirTrust, &note)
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
	if !down || used.After(note.At) {
		u.forgetStop(ctx)
		return false, nil
	}
	// With the mark of an undoing that had not begun to replace the data it would refuse.
	if err = u.unmarkLive(); err != nil {
		return false, err
	}
	if err = u.Method.Start(ctx); err != nil {
		return false, fmt.Errorf("start the service, which an updater that was ended had stopped: %w", err)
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
