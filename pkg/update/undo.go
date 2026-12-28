// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
)

// undo puts back the state copy in work and the release a began from, after a failed
// update. If it did not get to replace the data, the service is started again.
func (u *Updater) undo(ctx context.Context, log *slog.Logger, work, previous string, a attempt) (bool, error) {
	live := u.liveState()
	restored, err := u.goBack(ctx, log, work, previous, a)
	if !restored {
		err = u.startUnreplaced(ctx, live, err)
	}
	return restored, err
}

func (u *Updater) goBack(ctx context.Context, log *slog.Logger, work, previous string, a attempt) (bool, error) {
	restored, reinstalled := filepath.Join(work, restoredName), filepath.Join(work, reinstalledName)
	if err := errors.Join(os.RemoveAll(restored), os.RemoveAll(reinstalled), syncDirs(work)); err != nil {
		return false, err
	}
	if err := u.stop(ctx); err != nil {
		return false, fmt.Errorf("stop the service: %w", err)
	}
	if err := u.waitForHolder(ctx, dataStays); err != nil {
		return false, err
	}
	if err := u.holdRoomAgain(ctx, log, work); err != nil {
		return false, err
	}
	if err := u.noteUnmarked(ctx, work); err != nil {
		return false, err
	}
	if err := u.shutOut(ctx, false); err != nil {
		return false, err
	}
	if err := u.keepNewer(ctx, log, work, a.To); err != nil {
		return false, err
	}
	current := filepath.Join(work, currentName)
	switch {
	case exists(current):
	case u.mixed():
		current = ""
	default:
		// It could not be kept, but nothing has replaced it yet. After a cut it may
		// be the older state, with what AfterRestore made of that.
		current = u.DataDir
	}
	return u.restore(ctx, func(ctx context.Context, artifact string) error {
		// The state went live just now. The mark must not reach the disk before it.
		if err := u.flushInstalled(); err != nil {
			return err
		}
		if err := atomicfile.WriteFile(restored, []byte("{}\n"), 0o600); err != nil {
			return err
		}
		u.step()
		return u.marked(log, reinstalled, u.putOn(a.From, u.Method.Reapply))(ctx, artifact)
	}, previous, filepath.Join(work, stateName), a.From, u.adapt(ctx, current))
}

// startUnreplaced starts the service after an undoing that ended with err before it had
// replaced the data. The installed release starts on them as it would at the next boot. Who
// has to make room or save something may need it for that. live is what [Updater.liveState]
// was at the beginning. If the data are another release's by now, the start is left to the
// next run or the next boot, where the installed release brings them up to date. It gets its
// mark back in any case, or it would refuse to start.
func (u *Updater) startUnreplaced(ctx context.Context, live string, err error) error {
	if u.mixed() {
		return err
	}
	if markErr := u.giveMarkBack(); markErr != nil {
		return errors.Join(err, markErr)
	}
	if u.down || u.liveState() != live || errors.Is(err, errCutTooOften) {
		return err
	}
	if startErr := u.Method.Start(ctx); startErr != nil {
		return errors.Join(err, fmt.Errorf("start the service again: %w", startErr))
	}
	return err
}

// keepNewer copies the live data into work before undo replaces it. No copy, no
// undoing, with one exception: a new release that has never answered. Such a release
// can have saved something, and that is then lost, but nobody has worked with it, and
// a service that runs again matters more. The mark tells every run whether the release
// has answered. After a cut it explains only a copy that had no room.
func (u *Updater) keepNewer(ctx context.Context, log *slog.Logger, work, to string) error {
	u.unkept = false
	// After a cut the release that was put on has to be the one installed: under the old one,
	// put back by hand, people may have worked since.
	unused := !u.served && (!u.settles || strings.TrimPrefix(u.Running, "v") == to) &&
		(u.markSays(undoingName, to) || u.markSays(unansweredName, to))
	if u.replacedIn(work) {
		if u.mixed() {
			return nil // nothing has run on it, and what was whole is kept
		}
		err := u.keepSince(work)
		if err == nil || !unused || u.answered || !diskFull(err) {
			return err
		}
		u.goBackWithoutCopy(ctx, log, err)
		return nil
	}
	// A copy left by an attempt that replaced nothing is out of date.
	if err := os.RemoveAll(filepath.Join(work, currentName)); err != nil {
		return err
	}
	err := u.keepCurrentState(work)
	if err == nil {
		return nil
	}
	if !unused || u.answered || u.settles && !diskFull(err) {
		// Neither the held room nor the download is given up for the copy: the data would then
		// be safe and the way back gone, or the package that is needed if the release comes up.
		return u.notKept(work, err)
	}
	u.goBackWithoutCopy(ctx, log, err)
	return nil
}

// mostKeptBack is more than a file system keeps for itself. A full disk that counts more than
// that as free lacks something else, such as a quota or places for files.
const mostKeptBack = 256 << 20

// fullError is a full disk, of which left bytes were still counted as free. The system keeps
// them back, so they are no room for a later try either.
type fullError struct {
	error

	left uint64
}

func (e *fullError) Unwrap() error { return e.error }

// notKept is why the undoing that dir is for is put off: err kept the live data from being
// copied. The room it names is enough for the next run. It is asked once for an error.
func (u *Updater) notKept(dir string, err error) error {
	err = fmt.Errorf("the data is not replaced, because no copy of it could be made: %w", err)
	if !diskFull(err) {
		return err
	}
	need, sizeErr := u.roomToUndo(dir)
	free, freeErr := u.free(dir, need) // where the copy went
	if sizeErr != nil || freeErr != nil {
		return err
	}
	if full, ok := errors.AsType[*fullError](err); ok {
		if full.left > mostKeptBack {
			return fmt.Errorf("%w. The disk with %s says that it has room, and gives out none. "+
				"Look for a quota, or for too many files. Then %s, or wait for the next run", err, u.place, u.Product.runUpdate())
		}
		free -= min(free, full.left)
	}
	if free >= need {
		return fmt.Errorf("%w. %s has enough room by now, so %s, or wait for the next run", err, u.place, u.Product.runUpdate())
	}
	// Only its words: why the attempt failed is something else.
	room := &NoRoomError{Place: u.place, Need: need, Free: free}
	return fmt.Errorf("%w. %s. The undoing waits for that room. Then %s, or wait for the next run", err, room.Error(), u.Product.runUpdate())
}

func (u *Updater) goBackWithoutCopy(ctx context.Context, log *slog.Logger, why error) {
	u.unkept = true
	log.ErrorContext(ctx, "the older data goes back without a copy of the current data; "+
		"what the new release saved since its start is lost",
		"event", "update.current_copy_failed", "error", why)
}
