// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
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
	if running, err := u.updateRunning(); err != nil {
		return fmt.Errorf("%w: see whether one is running: %w\n"+
			"If you know that none is, delete this and try again: %s", ErrCannotTell, err, removeCommand(u.runningDir()))
	} else if running {
		return errRunningNow
	}
	folder, err := u.unfinishedFolder()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCannotTell, err)
	}
	if folder != "" {
		return fmt.Errorf("%w. To finish it, %s.\nIts folder is %s\n"+
			"To remove the product without finishing it, delete that folder first, after which the data may be unusable: %s",
			ErrUnfinished, c.Product.runUpdate(), folder, removeCommand(folder))
	}
	if damaged, err := u.damaged(); err != nil {
		return fmt.Errorf("%w: %w\nWhat cannot be read is in %s\n"+
			"If an update is running, try again when it has ended. The folder may hold the only whole copy of the data. To remove the product all the same, delete it first: %s",
			ErrCannotTell, err, damaged, removeCommand(damaged))
	}
	return nil
}

// errRunningNow is the answer while an update is under way, from its download
// on. It would put the product back after a removal.
var errRunningNow error = runningNowError{}

type runningNowError struct{}

func (runningNowError) Error() string { return "an update is running; wait until it has ended" }
func (runningNowError) Unwrap() error { return ErrUnfinished }

// removeCommand is what an administrator types to delete path.
func removeCommand(path string) string {
	if runtime.GOOS == "windows" {
		return "Remove-Item -Recurse -Force '" + strings.ReplaceAll(path, "'", "''") + "'"
	}
	return "sudo rm -rf '" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// damaged is what the updater left that may say that an update or a rollback was
// cut short and cannot be read, with the reason. A run passes over it, as it can
// finish nothing from it. That is no reason to delete it with the product.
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
			return place, err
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
	if !ownDir(folder, dir, u.DataDirTrust) {
		return nil
	}
	var found bool
	if isPoint {
		var begun bool
		if begun, err = revertBegun(folder); begun {
			found, err = readIn(folder, pointName, new(RollbackPoint))
		}
	} else {
		found, err = readIn(folder, attemptName, new(attempt))
	}
	if err == nil && found {
		// It is readable, but a run passes over a folder others may use.
		err = checkOpenedPrivateDir(folder, dir, u.DataDirTrust)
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
