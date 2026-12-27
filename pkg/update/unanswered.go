// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/flush"
	"github.com/MustardSeedNetworks/roots/internal/regularfile"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// After a power cut an updater cannot see whether the new release has ever answered
// anyone, and so whether its data may be replaced when there is no room to keep them.
// The mark says that it has not. The updater writes it before the new release goes on,
// and the release takes it back before it serves ([Product.Answering]). A mark that has
// to be written later could fail on a full disk, and its absence would say the wrong thing.
//
// Nothing keeps a service from starting while an updater works on its data. So the mark
// is the lock as well: both sides take it by renaming it, and only one rename succeeds.
// The release that has it may serve. Once the updater has it, [CheckState] refuses every
// release that starts, and one that had started before does not get to serve.

const (
	// unansweredName is the mark.
	unansweredName = "update-unanswered.json"
	// undoingName is the mark once the updater has taken it. If the entries of the data
	// directory are not of two versions, nothing has been replaced yet.
	undoingName = "update-undoing.json"
	// answeredName is the mark once a release has taken it, or an updater has dropped it for
	// one. It says that the data are still those the mark was written for, and goes with the
	// next start or the next update.
	answeredName = "update-answered.json"
)

// unansweredMode leaves the mark to the service's account, which owns it.
const unansweredMode fs.FileMode = 0o600

type unanswered struct {
	Version string `json:"version"`
}

// errUndoBegun refuses to serve on data that an updater replaces, or has replaced.
var errUndoBegun = errors.New("the update to this release is being undone, so it does not serve")

// marksSeen has the data directories in which this process found the mark as it started.
var marksSeen sync.Map

// Answering is for [httpserver.Config.BeforeServing]. What it returns takes back the mark
// that says that this release has not answered yet. On an error the release must not
// serve: an updater may be replacing its data, or a later one would take them for data that
// nobody has worked with. So everything in the service that saves something starts only
// after this has returned, listeners for data from outside included.
func (p Product) Answering(dataDir string) func() error {
	return func() error {
		data, err := OpenDataDir(dataDir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer data.Close()
		if err = takeToAnswer(data, sawMark(dataDir)); err != nil {
			return fmt.Errorf("take back that this release has not answered yet: %w", err)
		}
		marksSeen.Delete(seenKey(dataDir))
		return nil
	}
}

// markTries is more often than an updater can put its mark back meanwhile.
const markTries = 3

func takeToAnswer(data *os.Root, seen bool) error {
	for range markTries {
		err := takeMark(data, unansweredName, answeredName)
		if err == nil {
			return dropAnswered(data)
		}
		if diskFull(err) && dirsFlush {
			// A full APFS can refuse a new name. Removing the mark takes it just as well: of
			// that and the updater's rename only one succeeds. Windows cannot put it on the
			// disk that the name is gone.
			if err = data.Remove(unansweredName); err == nil {
				return syncDir(data, ".")
			}
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if has(data, undoingName) {
			return errUndoBegun
		}
		if has(data, unansweredName) {
			continue // an updater put it back in between
		}
		if has(data, answeredName) {
			return dropAnswered(data) // a start that was cut off had taken it, or an updater dropped it
		}
		if seen {
			return errUndoBegun // that is over, and these are other data
		}
		// An earlier start may have removed the mark and failed to flush that. It is no reason
		// not to serve on any other start.
		if err = syncDir(data, "."); err != nil {
			slog.Default().Warn("the names in the data directory cannot be written out",
				"event", "update.mark_not_flushed", "folder", filepath.Clean(data.Name()), "error", err)
		}
		return nil
	}
	return errUndoBegun
}

// dropAnswered puts on the disk that a release has the mark, and removes it.
func dropAnswered(data *os.Root) error {
	if err := syncDir(data, "."); err != nil {
		return err
	}
	// Where a directory cannot be flushed the old name may come back after a power cut.
	// Emptying the file reaches the disk before this returns, and it then says nothing.
	if err := emptyMark(data, answeredName); err != nil && !dirsFlush {
		return err
	}
	_ = data.Remove(answeredName) // it says nothing any more, and the next start tries again
	return nil
}

func emptyMark(data *os.Root, name string) error {
	return patiently(func() error {
		file, err := openMark(data, name)
		if err != nil {
			return err
		}
		return errors.Join(file.Truncate(0), flush.File(file), file.Close())
	})
}

// openMark opens the regular file name to change it, and follows no link.
func openMark(data *os.Root, name string) (*os.File, error) {
	listed, err := data.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !listed.Mode().IsRegular() {
		return nil, regularfile.ErrNot
	}
	file, err := data.OpenFile(name, os.O_WRONLY|openNonblock, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err == nil && !os.SameFile(listed, opened) {
		err = regularfile.ErrNot
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// flushMark puts the mark's new name on the disk where that cannot be done for its
// directory: Windows keeps the name of a file with the file as well.
func flushMark(data *os.Root, name string) error {
	if dirsFlush {
		return syncDir(data, ".")
	}
	return patiently(func() error {
		file, err := openMark(data, name)
		if err != nil {
			return err
		}
		return errors.Join(flush.File(file), file.Close())
	})
}

// takeMark renames the mark. An error is fs.ErrNotExist if the other side has it.
func takeMark(data *os.Root, from, to string) error {
	return patiently(func() error { return data.Rename(from, to) })
}

// has reports name in data, also if that cannot be told: every answer to it is then to
// refuse or to try again.
func has(data *os.Root, name string) bool {
	_, err := data.Lstat(name)
	return !errors.Is(err, fs.ErrNotExist)
}

func seenKey(dataDir string) string {
	if abs, err := filepath.Abs(dataDir); err == nil {
		return abs
	}
	return filepath.Clean(dataDir)
}

func sawMark(dataDir string) bool {
	_, saw := marksSeen.Load(seenKey(dataDir))
	return saw
}

// noteMark remembers for [Product.Answering] that the mark was there when this process
// looked. If it is gone by then and nobody of this release took it, the data are others.
func noteMark(dataDir string) {
	if exists(filepath.Join(dataDir, unansweredName)) {
		marksSeen.Store(seenKey(dataDir), true)
	}
}

// writeMark says that the release to, which is about to go on, has not answered yet. It is
// on the disk, and the service's own, before anyone can find it.
func (u *Updater) writeMark(to string) error {
	raw, err := json.Marshal(unanswered{Version: to})
	if err != nil {
		return err
	}
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	// One that an earlier update left must not speak for this one.
	if err = ignoreMissing(data.Remove(answeredName)); err != nil {
		return err
	}
	if err = writeIn(data, unansweredName, append(raw, '\n'), unansweredMode); err != nil {
		return err
	}
	u.step()
	return nil
}

// isMark reports a file of the mark's. No copy of the data takes one.
func isMark(name string) bool {
	return name == unansweredName || name == undoingName || name == answeredName
}

func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// markSays reports whether name is the mark of the update to version. One that is empty or
// damaged says nothing.
func (u *Updater) markSays(name, version string) bool {
	var mark unanswered
	found, err := readFile(u.DataDir, name, &mark)
	return err == nil && found && mark.Version == version
}

// settleMark brings the mark in order for a run that finishes an update that was cut
// off. With entries of two versions the undoing is under way and goes on. Otherwise
// nothing was replaced, so the release gets its mark back, or if another one is installed,
// that may have been worked with and there is none.
func (u *Updater) settleMark(installed bool) error {
	if u.mixed() {
		return nil
	}
	if !installed {
		return u.dropMarks()
	}
	return u.giveMarkBack()
}

func (u *Updater) giveMarkBack() error {
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	if info, statErr := data.Lstat(undoingName); statErr == nil && info.Size() == 0 {
		return errors.Join(handMarkOver(data), syncDir(data, ".")) // there was none before
	}
	if err = ignoreMissing(takeMark(data, undoingName, unansweredName)); err != nil {
		return fmt.Errorf("let the release start again: %w", err)
	}
	return syncDir(data, ".")
}

func (u *Updater) dropMarks() error {
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	return errors.Join(handMarkOver(data), syncDir(data, "."))
}

// handMarkOver drops the mark for a release, also one that an updater had taken without
// replacing anything then. A release that saw it as it started, and has not got to serve
// yet, would take a mark that is just gone for data that were replaced.
func handMarkOver(data *os.Root) (err error) {
	for _, name := range []string{undoingName, unansweredName} {
		dropped := takeMark(data, name, answeredName)
		if diskFull(dropped) {
			// Such a release then refuses, and serves when it is started again.
			dropped = patiently(func() error { return data.Remove(name) })
		}
		err = errors.Join(err, ignoreMissing(dropped))
	}
	return err
}

// errAnsweredSince keeps the data of a release that answered after all.
var errAnsweredSince = errors.New("the data is not replaced, because the new release has answered since and there is " +
	"no room for a copy of what it saved")

const (
	// holderPatience is how long the instance lock may still be held once the service has stopped.
	holderPatience = 5 * time.Second
	// holderWait is how long a run waits, with the service stopped, for a process that somebody
	// started by hand. The next run by itself can be a day away.
	holderWait = 10 * time.Minute
	// holderLatest is how long after its begin a run may still do so. A host that limits the
	// job has to leave the release it goes back to [StartLimit] after that.
	holderLatest = 30 * time.Minute
)

// copyAtRest makes the copy that an undoing goes back to. Nobody is shut out for it, so that a
// cut does not keep the service down. If somebody started the product by hand meanwhile, also
// if it has ended again, the copy can be of two moments and is made once more. ready is called
// before each, when nobody has the data.
func (u *Updater) copyAtRest(ctx context.Context, state string, ready func()) error {
	copied := u.copied
	if copied == nil {
		copied = func() {}
	}
	var holder instance.Info
	for range 2 {
		if err := u.waitForHolder(ctx, notUpdated); err != nil {
			return err
		}
		ready()
		before, err := u.lastHeld()
		if err != nil {
			return err
		}
		if err = copyState(u.DataDir, state, u.Product.KeepOnRollback, copied); err != nil {
			return fmt.Errorf("copy the state directory: %w", err)
		}
		after, err := u.lastHeld()
		var held bool
		if err == nil {
			holder, held, err = instance.Probe(u.LockDir)
		}
		if err != nil || !held && after.Equal(before) {
			return err
		}
		u.log().WarnContext(ctx, u.Product.Name+" was started by hand while its data were copied; that copy is not used",
			"event", "update.copied_in_use", "pid", holder.PID)
		if err = errors.Join(os.RemoveAll(state), writeOutDeleted(filepath.Dir(state))); err != nil {
			return err
		}
	}
	return &inUseError{product: u.Product, pid: holder.PID, outcome: notUpdated}
}

// lastHeld is when a process last took the instance lock, or later: it writes its record then.
// Looking for a holder writes nothing.
func (u *Updater) lastHeld() (time.Time, error) {
	info, err := os.Lstat(filepath.Join(u.LockDir, instance.LockFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

// shutOut makes [CheckState] refuse, and then makes sure that nobody works with the data. It
// comes before the data are copied, or somebody could start the product, save something and
// end it again before they are replaced, and that would be in no copy. It takes the mark. If
// there is none, as in a rollback or once a release has served, an empty one does the same.
//
// A full disk can refuse both until the room for the undoing is given back. takeData, which
// comes after that, then does this, and is the last chance. If the product was started by hand
// in between, nothing is replaced.
func (u *Updater) shutOut(ctx context.Context, last bool) error {
	if u.mixed() {
		return nil // that refuses as well
	}
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	if !last {
		u.open = false
	}
	if !has(data, undoingName) {
		err = takeMark(data, unansweredName, undoingName)
		if u.unmarked = errors.Is(err, fs.ErrNotExist); u.unmarked {
			u.unmarked = !has(data, answeredName)
			err = writeIn(data, undoingName, nil, unansweredMode)
		}
		if err == nil {
			err = flushMark(data, undoingName)
		}
		if err == nil && !last {
			err = u.failing(filepath.Join(u.DataDir, undoingName))
		}
		if !last && diskFull(err) {
			before, heldErr := u.lastHeld()
			if heldErr != nil {
				return errors.Join(heldErr, u.giveMarkBack())
			}
			u.open, u.openSince = true, before
			u.log().WarnContext(ctx, "the disk is too full to keep the product from being started by hand yet",
				"event", "update.not_shut_out", "error", err)
			if err = u.giveMarkBack(); err != nil {
				return err
			}
			return u.checkNobodyHolds(ctx, time.Time{}, dataStays)
		}
		if err != nil {
			return errors.Join(fmt.Errorf("the data is not replaced, because %s could still be started by hand: %w",
				u.Product.Name, err), u.giveMarkBack())
		}
		u.step()
	}
	// One that was handed over to a release which then did not come up.
	err = ignoreMissing(patiently(func() error { return data.Remove(answeredName) }))
	if err == nil {
		err = u.checkNobodyHolds(ctx, time.Time{}, dataStays)
	}
	if err != nil {
		return errors.Join(err, u.giveMarkBack())
	}
	return nil
}

// takeData comes right before the data are replaced. Without a copy the mark has to be there
// still.
func (u *Updater) takeData(ctx context.Context, work string) error {
	if err := u.shutOut(ctx, true); err != nil {
		return err
	}
	if u.open {
		u.open = false
		if used, err := u.lastHeld(); err != nil || !used.Equal(u.openSince) {
			return errors.Join(err, fmt.Errorf("the data is not replaced, because %s was started by hand while they were copied, "+
				"and what it saved may be in no copy: %s, or wait for the next run", u.Product.Name, u.Product.runUpdate()))
		}
	}
	if u.unkept && !u.markSays(undoingName, u.to) {
		return errAnsweredSince
	}
	// Data that an earlier run has put back have no mark either.
	if u.unmarked && u.liveState() != liveOlder && exists(filepath.Join(work, attemptName)) {
		u.noteServed(ctx, work)
	}
	return nil
}

// noteUnmarked is noteServed if the release has taken its mark. It comes before anything of
// the updater's changes that. A full disk can refuse it, and takeData then does it.
func (u *Updater) noteUnmarked(ctx context.Context, work string) error {
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	if !has(data, unansweredName) && !has(data, undoingName) && !has(data, answeredName) &&
		!u.mixed() && u.liveState() != liveOlder {
		u.noteServed(ctx, work)
	}
	return nil
}

// noteServed keeps for a run after a cut that the release had begun to serve.
func (u *Updater) noteServed(ctx context.Context, work string) {
	u.served = true
	if err := atomicfile.WriteFile(filepath.Join(work, servedName), []byte("{}\n"), 0o600); err != nil {
		u.log().WarnContext(ctx, "that the new release had begun to serve could not be recorded; after a cut the outcome does not tell it",
			"event", "update.served_not_recorded", "error", err)
	}
	u.step()
}

// servedName is in an attempt's folder from before its data are replaced: the data that go
// back do not tell a run after a cut what this one knows.
const servedName = "served.json"

// What a run says that another copy of the product kept from its work.
const (
	notUpdated    = "the update did not begin"
	notRolledBack = "the rollback did not begin"
	dataStays     = "the data is not replaced"
)

// inUseError is a run that changed no data because another copy of the product has them.
type inUseError struct {
	product Product
	pid     int
	outcome string
}

func (e *inUseError) Error() string {
	process, next := "", e.product.runUpdate()
	if e.pid != 0 {
		process = fmt.Sprintf(" as process %d", e.pid)
	}
	if e.outcome == notRolledBack {
		next = "ask for the rollback again"
	}
	return fmt.Sprintf("%s, because another copy of %s is running%s: stop it, then %s", e.outcome, e.product.Name, process, next)
}

// waitForHolder waits for a process that has the data and does not end with the service. It
// comes before the data are copied, or what that saves meanwhile would not be in the copy.
// Nothing is held that the process could need: no mark is taken yet, and it may save.
func (u *Updater) waitForHolder(ctx context.Context, outcome string) error {
	if u.holderUntil.IsZero() {
		u.holderUntil = holderDeadline(u.began, time.Now(), cmp.Or(u.holderWait, holderWait))
	}
	return u.checkNobodyHolds(ctx, u.holderUntil, outcome)
}

func holderDeadline(began, now time.Time, wait time.Duration) time.Time {
	until, latest := now.Add(wait), began.Add(holderLatest)
	if latest.Before(until) {
		return latest
	}
	return until
}

// checkNobodyHolds refuses if a process still has the data at until, or shortly after now if
// that is later.
func (u *Updater) checkNobodyHolds(ctx context.Context, until time.Time, outcome string) error {
	stopped, waits, waiting := false, false, 0
	began := time.Now()
	if soon := began.Add(min(cmp.Or(u.holderWait, holderPatience), holderPatience)); until.Before(soon) {
		until = soon
	}
	for {
		holder, held, err := instance.Probe(u.LockDir)
		if err != nil {
			return fmt.Errorf("see whether %s still runs: %w", u.Product.Name, err)
		}
		if !held {
			if waits {
				u.log().InfoContext(ctx, "the process that had the data has ended",
					"event", "update.holder_ended", "pid", waiting, "took", time.Since(began).Round(time.Second))
			}
			return nil
		}
		if !stopped { // it may have been started since
			if err = u.stop(context.WithoutCancel(ctx)); err != nil {
				return fmt.Errorf("stop the service: %w", err)
			}
			stopped = true
			continue
		}
		if time.Now().After(until) {
			return &inUseError{product: u.Product, pid: holder.PID, outcome: outcome}
		}
		if !waits {
			waits, waiting = true, holder.PID
			if u.onWait != nil {
				u.onWait()
			}
			u.log().WarnContext(ctx, u.Product.Name+" was started by hand and has the data; the update waits for that process to end",
				"event", "update.holder_waits", "pid", holder.PID, "until", until.Format(time.RFC3339))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(healthPoll):
		}
	}
}

// sinceServed tells what became of what was saved since the update began, if a release had
// begun to serve by then. kept is where a copy of the data is said to be, or nothing.
func (u *Updater) sinceServed(kept string) string {
	if !u.served || kept == "" {
		return ""
	}
	return " (it had begun to serve: what was saved since the update began is in that copy, not in the data that is live now)"
}
