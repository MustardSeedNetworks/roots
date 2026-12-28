// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// Undoing an update puts older data in the place of what a release has been
// running on. That is not deleted: it is set aside where only the verb can write,
// and whoever misses something can take it from there. What the last undoing
// replaced is kept, and only the next one, or removing the product with its data,
// takes it away.

const (
	// replacedDataName ends the name of the directory it is in. An uninstaller that
	// deletes the updater's staging directories deletes this one with them.
	replacedDataName = "replaced-data"
	// dataName is the data as it was when the undoing began.
	dataName = "data"
	// sinceName and a number name what was live when an undoing that was cut short
	// went on: a release may have saved to it in between.
	sinceName = "since-"
	// beforeName is the data from before an update, if settling it left the live data as
	// they were.
	beforeName = "before"
	aboutName  = "about.json"
	// maxSince bounds those. An undoing that keeps being cut short is then left to
	// an administrator, and so is the data.
	maxSince = 3
)

// aboutReplaced says what was set aside.
type aboutReplaced struct {
	// At is when it was replaced, or when the installation began if the live data stayed.
	// Release is the one that had been running on the data, or was being installed.
	At      time.Time `json:"at"`
	Release string    `json:"release"`
}

func (u *Updater) replacedDir() string {
	return filepath.Join(u.place, u.stagingPrefix()+replacedDataName)
}

// setAside moves copies, which has their names in dir and once set aside, to their
// place, and returns where that is, or nothing if there are none. It can be cut short
// anywhere and run again.
func (u *Updater) setAside(dir string, want aboutReplaced, copies map[string]string) (string, error) {
	kept, next := u.replacedDir(), u.replacedDir()+".new"
	// Only what this very attempt left there is gone on with.
	ours := func(place string) bool { return u.isAbout(place, want) }
	if err := u.failing(next); err != nil {
		return "", err
	}
	if !ours(next) {
		if err := os.RemoveAll(next); err != nil {
			return "", err
		}
		if len(copies) == 0 {
			if ours(kept) {
				return kept, nil // a run that was cut short moved it
			}
			return "", nil
		}
		if err := makePrivateDir(next, u.DataDirTrust); err != nil {
			return "", err
		}
		if err := writePrivate(filepath.Join(next, aboutName), want); err != nil {
			return "", err
		}
		u.step()
	}
	for from, to := range copies {
		if err := rename(filepath.Join(dir, from), filepath.Join(next, to)); err != nil {
			return "", err
		}
		u.step()
	}
	if err := errors.Join(syncDirs(next, dir, u.place), os.RemoveAll(kept)); err != nil {
		return "", err
	}
	u.step()
	if err := errors.Join(rename(next, kept), syncDirs(u.place)); err != nil {
		return "", err
	}
	u.step()
	return kept, nil
}

// isAbout reports that what is set aside in place is what want says.
func (u *Updater) isAbout(place string, want aboutReplaced) bool {
	var about aboutReplaced
	return readPrivate(place, aboutName, u.DataDirTrust, &about) == nil &&
		about.Release == want.Release && about.At.Equal(want.At)
}

// copiesIn has the copies of replaced data that are in dir, and their names once set aside.
func copiesIn(dir string) map[string]string {
	copies := map[string]string{currentName: dataName}
	for n := range maxSince {
		copies[since(n)] = since(n)
	}
	maps.DeleteFunc(copies, func(from, _ string) bool { return !exists(filepath.Join(dir, from)) })
	return copies
}

func (u *Updater) failing(path string) error {
	if u.fault == nil {
		return nil
	}
	return u.fault(path)
}

func since(n int) string { return sinceName + strconv.Itoa(n+1) }

// replacedIn reports that a state copy in dir went live, or was about to.
func (u *Updater) replacedIn(dir string) bool {
	return exists(filepath.Join(dir, stateName+begunSuffix))
}

// writtenAt is when the file was written, and not when it was renamed.
func writtenAt(file string) time.Time {
	info, err := os.Lstat(file)
	if err != nil {
		return time.Now().UTC()
	}
	return info.ModTime().UTC()
}

// keptCopy says in an outcome where data went that is not live any more.
type keptCopy struct {
	words  string // for the message, with a space in front
	folder string
	// served is a release that had begun to serve before its data were replaced.
	served bool
}

func (k keptCopy) String() string {
	if k.served {
		return k.words + " (it had begun to serve: what was saved since the update began is in that copy, not in the data that is live now)"
	}
	return k.words
}

// says is outcome, whose message has k already, with the codes for k.
func (k keptCopy) says(outcome error) error {
	if k.folder == "" {
		return outcome
	}
	outcome = says(outcome, textDataKept, apierr.Values{"folder": k.folder})
	if k.served {
		outcome = says(outcome, textSavedSince, nil)
	}
	return outcome
}

// keepReplaced sets aside what dir holds of replaced data before dir is removed.
// where tells an administrator. If the data could not be moved it is still in dir,
// which must then stay, and moved is false. served says that release had begun to serve.
func (u *Updater) keepReplaced(
	ctx context.Context, log *slog.Logger, dir, release string, served bool,
) (where keptCopy, moved bool) {
	if !u.replacedIn(dir) {
		return keptCopy{}, true
	}
	about := aboutReplaced{At: writtenAt(filepath.Join(dir, stateName+begunSuffix)), Release: release}
	at := about.At.Format(time.RFC3339)
	path, err := u.setAside(dir, about, copiesIn(dir))
	switch {
	case err != nil:
		log.ErrorContext(ctx, "the data that was replaced could not be moved",
			"event", "update.set_aside_failed", "folder", dir, "error", err)
		path = dir
	case path == "":
		return keptCopy{}, true
	default:
		log.InfoContext(ctx, "the data that was replaced is kept",
			"event", "update.replaced_data_kept", "folder", path, "release", release, "replaced_at", at)
	}
	return keptCopy{
		words:  fmt.Sprintf(" (the data in use with %s installed, replaced at %s, is kept in %s)", release, at, path),
		folder: path, served: served,
	}, err == nil
}

// keepBefore is keepReplaced for an update that is settled with the live data as they
// are, which release may have changed last. The copy from before the update is then set
// aside as well: nobody can tell which of the two is wanted. It is of no use if it went
// live, which restored says, or if the new release cannot have run.
func (u *Updater) keepBefore(
	ctx context.Context, log *slog.Logger, work string, a attempt, release string, restored bool,
) (where keptCopy, moved bool) {
	_, err := os.Lstat(filepath.Join(work, installingName))
	if restored || errors.Is(err, fs.ErrNotExist) { // one that cannot be read is there
		return u.keepReplaced(ctx, log, work, a.To, u.served)
	}
	copies := copiesIn(work)
	if exists(filepath.Join(work, stateName)) {
		copies[stateName] = beforeName
	}
	path, err := u.setAside(work, aboutBefore(work, a), copies)
	switch {
	case err != nil:
		log.ErrorContext(ctx, "the copy of the data from before the update could not be moved",
			"event", "update.set_aside_failed", "folder", work, "error", err)
	case path == "":
		return keptCopy{}, true
	default:
		log.InfoContext(ctx, "the live data stay as they are, and the copy from before the update is kept",
			"event", "update.data_before_kept", "folder", path, "release", a.From)
	}
	before := u.beforeIn(work)
	return keptCopy{
		words: fmt.Sprintf(" (the data stay as they are, and %s may have changed them last; the copy from before the update is kept in %s)",
			release, before),
		folder: before,
	}, err == nil
}

func aboutBefore(work string, a attempt) aboutReplaced {
	return aboutReplaced{At: writtenAt(filepath.Join(work, installingName)), Release: a.To}
}

// movedBefore reports that a run which was cut short has moved the copy of the data from
// before the update in work.
func (u *Updater) movedBefore(work string, a attempt) bool {
	place := filepath.Dir(u.beforeIn(work))
	return place != work && u.isAbout(place, aboutBefore(work, a))
}

// beforeIn is where the copy of the data from before the update in work is. A run that
// was cut short may have set it aside already, first under the name that ends in .new:
// a copy without that ending can still be an earlier one.
func (u *Updater) beforeIn(work string) string {
	state := filepath.Join(work, stateName)
	for _, moved := range []string{filepath.Join(u.replacedDir()+".new", beforeName), filepath.Join(u.replacedDir(), beforeName)} {
		if !exists(state) && exists(moved) {
			return moved
		}
	}
	return state
}

// discard removes dir if the replaced data in it was moved.
func (u *Updater) discard(dir string, moved bool) error {
	if !moved {
		return nil
	}
	return removeDisposable(dir, u.DataDirTrust)
}

// errAsideFailed says that the copies of the replaced data in dir stay there, and
// the undoing open, until a run can move them.
func errAsideFailed(outcome, dir string) error {
	return says(says(fmt.Errorf("%s, but the data that was replaced could not be moved and is still in %s; "+
		"free some space or check that folder, and run the update again", outcome, dir),
		textDataKept, apierr.Values{"folder": dir}), textRunUpdate, nil)
}

var errCutTooOften = errors.New("it was cut short")

// keepSince copies the live data to dir before an undoing that was cut short
// replaces it once more. Without that copy the data must not be replaced. After
// maxSince copies an administrator has to look: the product stays stopped until
// one of them is removed and the update is run again.
func (u *Updater) keepSince(dir string) error {
	for n := range maxSince {
		name := filepath.Join(dir, since(n))
		if exists(name) {
			continue
		}
		if err := u.keepLive(name); err != nil {
			return u.notKept(dir, err)
		}
		return nil
	}
	return says(fmt.Errorf("%w %d times, and the data is not replaced again. %s holds a copy from each time, "+
		"%s to %s: save what you need from them, remove one, which deletes that copy for good, and %s. "+
		"The service stays stopped until then", errCutTooOften, maxSince+1, dir, since(0), since(maxSince-1), u.Product.runUpdate()),
		textTooManyCopies, apierr.Values{"folder": dir, "copies": maxSince})
}
