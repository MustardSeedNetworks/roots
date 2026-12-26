// SPDX-License-Identifier: BUSL-1.1

package update

import (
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
				"event", "update.mark_not_flushed", "folder", data.Name(), "error", err)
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
		return errors.Join(file.Truncate(0), file.Sync(), file.Close())
	})
}

// openMark opens the regular file name to change it, and follows no link.
func openMark(data *os.Root, name string) (*os.File, error) {
	listed, err := data.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !listed.Mode().IsRegular() {
		return nil, errNotRegular
	}
	file, err := data.OpenFile(name, os.O_WRONLY|openNonblock, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err == nil && !os.SameFile(listed, opened) {
		err = errNotRegular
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
		return errors.Join(file.Sync(), file.Close())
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
	const tmp = unansweredName + ".tmp"
	// One that an earlier update left must not speak for this one.
	if err = errors.Join(ignoreMissing(data.Remove(answeredName)), ignoreMissing(data.Remove(tmp))); err != nil {
		return err
	}
	file, err := data.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, unansweredMode)
	if err != nil {
		return err
	}
	_, err = file.Write(append(raw, '\n'))
	err = errors.Join(err, file.Sync(), file.Close())
	if err == nil {
		err = shareInDataDir(data, tmp)
	}
	if err == nil {
		err = data.Rename(tmp, unansweredName)
	}
	if err == nil {
		err = syncDir(data, ".")
	}
	if err != nil {
		return errors.Join(fmt.Errorf("write %s: %w", unansweredName, err), ignoreMissing(data.Remove(tmp)))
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
	return errors.Join(
		handMarkOver(data),
		ignoreMissing(patiently(func() error { return data.Remove(undoingName) })),
		syncDir(data, "."))
}

// handMarkOver drops the mark for a release. One that saw it as it started, and has not
// got to serve yet, would take a mark that is just gone for data that were replaced.
func handMarkOver(data *os.Root) error {
	err := takeMark(data, unansweredName, answeredName)
	if diskFull(err) {
		// Such a release then refuses, and serves when it is started again.
		err = patiently(func() error { return data.Remove(unansweredName) })
	}
	return ignoreMissing(err)
}

// errAnsweredSince keeps the data of a release that answered after all.
var errAnsweredSince = errors.New("the data is not replaced, because the new release has answered since and there is " +
	"no room for a copy of what it saved")

// holderPatience is how long the instance lock may still be held once the service has stopped.
const holderPatience = 5 * time.Second

// takeData makes sure that nobody works with the data, which are about to be replaced and
// of which there is no copy. After a power cut the mark has to be there still; the run that
// installed the release knows itself that it never answered as it should.
func (u *Updater) takeData(ctx context.Context) error {
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	err = takeMark(data, unansweredName, undoingName)
	switch {
	case errors.Is(err, fs.ErrNotExist) && u.settles:
		return errAnsweredSince
	case errors.Is(err, fs.ErrNotExist):
		u.served = true
		u.log().ErrorContext(ctx, "the new release had begun to serve; what was saved since its update began is lost",
			"event", "update.served_data_lost", "since", u.copiedAt.Format(time.RFC3339))
		return nil
	case err != nil:
		return err
	}
	if err = flushMark(data, undoingName); err != nil {
		return err
	}
	u.step()
	if !u.settles {
		return nil
	}
	if !u.markSays(undoingName, u.to) {
		return errAnsweredSince
	}
	// No release that starts from here on gets to the data, and one that started before
	// has to end.
	if err = u.stop(ctx); err != nil {
		return fmt.Errorf("stop the service: %w", err)
	}
	return u.checkNobodyHolds(ctx)
}

// checkNobodyHolds refuses while a process the service manager does not know has the data.
func (u *Updater) checkNobodyHolds(ctx context.Context) error {
	deadline := time.Now().Add(holderPatience)
	for {
		holder, held, err := instance.Probe(u.LockDir)
		if err != nil {
			return fmt.Errorf("see whether %s still runs: %w", u.Product.Name, err)
		}
		if !held {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the data is not replaced, because %s was started by hand and still runs as process %d: "+
				"stop it, then %s", u.Product.Name, holder.PID, u.Product.runUpdate())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(healthPoll):
		}
	}
}

// lostSince tells what is gone if a release had begun to serve, was not in order, and there
// was no room to keep its data.
func (u *Updater) lostSince() string {
	if !u.unkept || !u.served {
		return ""
	}
	return fmt.Sprintf(" (it had begun to serve, and no copy of its data could be made: what was saved since %s is gone)",
		u.copiedAt.Format(time.RFC3339))
}
