// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// ErrCannotTell is the answer to [Args.Unfinished] when what an update left
// behind cannot be read or is damaged.
var ErrCannotTell = errors.New("could not tell whether an update was cut off")

// answerTime bounds that question: a package manager waits for the answer.
const answerTime = 30 * time.Second

// inTime is what ask answers, or [ErrCannotTell] when that takes too long. A read
// that hangs cannot be stopped, so it is left behind. Only a command that ends right
// after may do that, never the daemon.
func inTime(ctx context.Context, ask func() error) error {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	answer := make(chan error, 1)
	go func() { answer <- ask() }()
	select {
	case err := <-answer:
		return err
	case <-ctx.Done():
		return fmt.Errorf("%w: reading the update's files did not end: %w\n"+
			"Try again. If that does not help, restart the host first", ErrCannotTell, ctx.Err())
	}
}

// sayWhatIsUnfinished answers Args.Unfinished from the updater's own folders. What
// the service account can write does not count, or it could block a removal.
func (c CLI) sayWhatIsUnfinished() error {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCannotTell, err)
	}
	return u.whatIsUnfinished()
}

func (u *Updater) whatIsUnfinished() error {
	if _, err := os.ReadDir(u.place); err != nil {
		return cannotRead(err)
	}
	if running, err := u.updateRunning(); err != nil {
		return fmt.Errorf("%w: see whether one is running: %w%s", ErrCannotTell, err,
			u.suggest("If you know that none is, delete this and try again", u.runningDir()))
	} else if running {
		return errRunningNow
	}
	folder, err := u.unfinishedFolder()
	if err != nil {
		return cannotRead(err)
	}
	if folder != "" {
		return fmt.Errorf("%w. To finish it, %s.\nIts folder is %s%s", ErrUnfinished, u.Product.runUpdate(), folder,
			u.suggest("To remove the product without finishing it, delete that folder first, "+
				"after which the data may be unusable", folder))
	}
	damaged, err := u.damaged()
	if err != nil && damaged == "" {
		return cannotRead(err)
	}
	if err != nil {
		return fmt.Errorf("%w: %w%s", ErrCannotTell, err,
			u.wayOut("To remove the product all the same, delete it first", damaged))
	}
	return nil
}

// cannotRead is the answer when a directory that others use too cannot be read.
// There is nothing in it to delete then.
func cannotRead(err error) error {
	return fmt.Errorf("%w: %w\nTry again. If that does not help, restart the host, and have its disk checked", ErrCannotTell, err)
}

// wayOut says what to do about a folder of the updater's that cannot be read. why is
// when to delete it.
func (u *Updater) wayOut(why, folder string) string {
	return "\nWhat cannot be read is in " + folder + "\n" +
		"If an update is running, try again when it has ended. The folder may hold the only whole copy of the data." +
		u.suggest(why, folder)
}

// leftoverNote is the line of its own that the reason of [Updater.leftover] starts
// with, by which the status finds it again.
const leftoverNote = "An earlier update or rollback was cut off and cannot be finished:"

// leftover is why nothing can finish an earlier run that was cut off, or nil. If that
// was a rollback, none is offered any more. It is not an [ErrCannotTell], which
// answers [Args.Unfinished] alone. The caller holds [Updater.holdRunning].
func (u *Updater) leftover(ctx context.Context) error {
	folder, cause := u.damaged()
	if cause == nil {
		return nil
	}
	rest := "\nTry again. If that does not help, restart the host, and have its disk checked"
	if folder != "" {
		why := "If the product runs and nobody needs the older data in it any more, move it elsewhere, or delete it"
		if folder == u.rollbackDir() {
			why = "While it is there, going back to the previous version is not possible. " + why
			u.forgetRollbackPoint(ctx)
		}
		rest = u.wayOut(why, folder)
		if exists(filepath.Join(folder, staysDownName)) {
			rest = "" // the outcome says what to do, and that is not to delete it
		}
	}
	u.log().ErrorContext(ctx, "an earlier update was cut off and cannot be finished",
		"event", "update.unfinished_unreadable", "folder", folder, "error", cause)
	// The way out comes last, and is what must not be cut.
	room := max(0, maxStatusError-len(leftoverNote)-1-len(rest))
	return errors.New(leftoverNote + "\n" + clip(cause.Error(), room) + rest)
}

// errRunningNow is the answer while an update is under way, from its download
// on. It would put the product back after a removal.
var errRunningNow error = runningNowError{}

type runningNowError struct{}

func (runningNowError) Error() string { return "an update is running; wait until it has ended" }
func (runningNowError) Unwrap() error { return ErrUnfinished }

// suggest is a line that says why and gives the command that deletes path. Only what
// the updater made itself may be in such a command, so for anything else the line
// says to move it away instead, and it is empty for a directory the updater works in.
func (u *Updater) suggest(why, path string) string {
	switch {
	case u.worksIn(path):
		return ""
	case !u.madeByUpdater(path):
		return "\nAn update does not give a folder this name. If you know what it is, move it elsewhere and try again"
	default:
		return "\n" + why + ": " + removeCommand(path)
	}
}

// worksIn reports whether path is the place, the data directory or a directory above
// either, by whatever name.
func (u *Updater) worksIn(path string) bool {
	path = filepath.Clean(path)
	for _, dir := range []string{u.place, u.DataDir} {
		for dir = filepath.Clean(dir); ; dir = filepath.Dir(dir) {
			if dir == path || samePath(dir, path) {
				return true
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	return false
}

// madeByUpdater reports whether path has exactly a name the updater gives, where it
// gives it. Up to v0.70 a staging directory had a number for a suffix.
func (u *Updater) madeByUpdater(path string) bool {
	if dir := filepath.Dir(path); !filepath.IsAbs(path) || dir != filepath.Clean(u.place) && dir != filepath.Dir(u.DataDir) {
		return false
	}
	name := filepath.Base(path)
	if suffix, staging := strings.CutPrefix(name, u.stagingPrefix()); staging {
		return stagingSuffix.MatchString(suffix)
	}
	return name == u.rollbackName() || name == filepath.Base(u.runningDir()) || name == filepath.Base(u.takenMark())
}

var stagingSuffix = regexp.MustCompile(`^([A-Z2-7]{26}|[0-9]{1,10})$`)

// removeCommand is what an administrator types to delete path. Only suggest uses it.
func removeCommand(path string) string {
	if runtime.GOOS == "windows" {
		return "Remove-Item -Recurse -Force -LiteralPath '" + strings.ReplaceAll(path, "'", "''") + "'"
	}
	return "sudo rm -rf '" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// damaged is what the updater left that may say that an update or a rollback was
// cut short and cannot be read, with the reason. A run passes over it, as it can
// finish nothing from it. That is no reason to delete it with the product. path is
// empty when a directory that others use too is what cannot be read.
func (u *Updater) damaged() (path string, err error) {
	places := []string{u.place}
	if beside := filepath.Dir(u.DataDir); !samePath(beside, u.place) {
		mark, found, err := u.readTaken()
		if err != nil && len(u.cutShortAndLeft()) > 0 {
			return u.takenMark(), err
		}
		if !found || mark.Open || err != nil {
			places = append(places, beside)
		}
	}
	for _, place := range places {
		entries, err := os.ReadDir(place)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		for _, entry := range entries {
			if !entry.IsDir() { // nor is a link; opendir follows none put there since
				continue
			}
			dir := filepath.Join(place, entry.Name())
			if err := u.damageIn(dir); err != nil {
				return dir, err
			}
		}
	}
	return "", nil
}

// damageIn is why it cannot be read whether an update or a rollback was cut short
// in dir, or nil when it can, or when dir is not the updater's.
func (u *Updater) damageIn(dir string) error {
	isPoint := filepath.Base(dir) == u.rollbackName()
	if !isPoint && !strings.HasPrefix(filepath.Base(dir), u.stagingPrefix()) {
		return nil
	}
	folder, err := opendir.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer folder.Close()
	// On Windows a link in a folder of the updater's own makes a run pass over it.
	// Whose the folder itself is has been judged before what is in it.
	judged := checkOpenedPrivateDir(folder, dir, u.DataDirTrust)
	linked := errors.Is(judged, securedir.ErrReparsePoint)
	if !linked && !ownDir(folder, dir, u.DataDirTrust) {
		return nil
	}
	var found bool
	if isPoint {
		var begun bool
		if begun, err = revertBegun(folder); begun {
			found, err = readIn(folder, pointName, new(RollbackPoint))
			if _, used := folder.Lstat(usedName); err == nil && !found && errors.Is(used, fs.ErrNotExist) {
				err = fmt.Errorf("%s is missing", pointName)
			}
		}
	} else {
		found, err = readIn(folder, attemptName, new(attempt))
		if err == nil && !found && (has(folder, leftToItselfName) || has(folder, staysDownName)) {
			err = fmt.Errorf("%s is missing", attemptName)
		}
	}
	if err == nil && found {
		// It is readable, but a run passes over a folder others may use.
		err = judged
	}
	if linked && err != nil {
		err = fmt.Errorf("%w\nRemove that link, and %s to finish it", err, u.Product.runUpdate())
	}
	return err
}

// revertBegun reports the marks of a rollback that was asked for or had started.
func revertBegun(folder *os.Root) (bool, error) {
	for _, mark := range []string{askedName, stateName + begunSuffix, forwardName} {
		if _, err := folder.Lstat(mark); !errors.Is(err, fs.ErrNotExist) {
			return err == nil, err
		}
	}
	return false, nil
}
