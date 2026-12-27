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
	"slices"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// disposableName says that nothing needs the folder it is in: the update has not
// touched the product yet, or its undoing is over. The mark is there before
// anything else is, and becomes attemptName when the attempt starts, so a folder
// never has both. A folder with neither can be the only whole copy of the data: a
// release that made one without a mark may have been cut off anywhere.
const disposableName = "disposable.json"

// markDisposable writes the first mark into the new folder work. It holds a
// already, so that starting the attempt is one rename.
func markDisposable(work string, a attempt) error {
	encoded, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err = atomicfile.WriteFile(filepath.Join(work, disposableName), encoded, 0o600); err != nil {
		return err
	}
	return syncDirs(filepath.Dir(work))
}

// clearDisposable removes the folders that earlier runs were cut off in and that
// nothing needs. It names the ones it cannot be sure of and leaves them. The
// caller holds [Updater.holdRunning], so no run is using any of them. If one of the
// runs had stopped the service, start starts it first; a folder stays until it has.
func (u *Updater) clearDisposable(ctx context.Context, start func(context.Context) error) {
	entries, err := os.ReadDir(u.place)
	if err != nil {
		u.log().Warn("what earlier updates left could not be looked for",
			"event", "update.leftover_unknown", "place", u.place, "error", err)
		return
	}
	for _, entry := range entries {
		// Data that was set aside is no attempt's: the undoing that kept it says where it is.
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), u.stagingPrefix()) ||
			strings.HasPrefix(entry.Name(), filepath.Base(u.replacedDir())) {
			continue
		}
		dir := filepath.Join(u.place, entry.Name())
		disposable, doubt := judgeFolder(dir, u.Running, u.DataDirTrust)
		if doubt != nil {
			u.log().Warn("an earlier update left a folder that may hold the only whole copy of the data; "+
				"if the product runs and nobody needs what is in it, delete it",
				"event", "update.leftover_kept", "folder", dir, "reason", doubt)
		}
		if !disposable {
			continue
		}
		if u.wantsRestart(dir) {
			if err = start(ctx); err != nil {
				u.log().Error("an update that was cut off had stopped the service, and it does not start",
					"event", "update.restart_failed", "error", err)
				u.stampDisposable(ctx, dir)
				continue
			}
			u.log().Info("started the service, which an update that was cut off had stopped", "event", "update.restarted")
		}
		if err = removeDisposable(dir, u.DataDirTrust); err != nil {
			u.log().Warn("what an earlier update left could not be removed",
				"event", "update.leftover_not_removed", "folder", dir, "error", err)
			continue
		}
		u.log().Info("removed what an earlier update left", "event", "update.leftover_removed", "folder", dir)
	}
}

// stampDisposable gives the mark of dir the time from which on somebody else's use of the
// data counts: a service can write to its lock until it has stopped, and one that does not
// start can have taken it.
func (u *Updater) stampDisposable(ctx context.Context, dir string) {
	now := time.Now()
	if err := os.Chtimes(filepath.Join(dir, disposableName), now, now); err != nil && !errors.Is(err, fs.ErrNotExist) {
		u.stopNotNoted(ctx, err)
	}
}

// startStopped starts the service that an earlier run had stopped, with the environment
// which that run may have saved.
func (u *Updater) startStopped(ctx context.Context) error {
	if err := u.findPlace(); err != nil {
		return err
	}
	if exists(filepath.Join(u.runningDir(), serviceName)) {
		u.resumeService(ctx, u.log(), u.runningDir())
	}
	return u.Method.Start(ctx)
}

// wantsRestart reports whether the update of the disposable folder dir was cut off
// with the service stopped, or about to be. If it was started since, somebody else has
// stopped it.
func (u *Updater) wantsRestart(dir string) bool {
	var a attempt
	if readPrivate(dir, disposableName, u.DataDirTrust, &a) != nil || !a.Restart {
		return false
	}
	mark, err := os.Lstat(filepath.Join(dir, disposableName))
	used, heldErr := u.lastHeld()
	return err != nil || heldErr != nil || !used.After(mark.ModTime())
}

// leftToStart reports whether [Updater.clearDisposable] would start the service.
func (u *Updater) leftToStart() bool {
	entries, err := os.ReadDir(u.place)
	return err == nil && slices.ContainsFunc(entries, func(entry fs.DirEntry) bool {
		dir := filepath.Join(u.place, entry.Name())
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), u.stagingPrefix()) {
			return false
		}
		disposable, _ := judgeFolder(dir, u.Running, u.DataDirTrust)
		return disposable && u.wantsRestart(dir)
	})
}

var (
	// errUnmarked is a folder that does not say whether it is needed.
	errUnmarked = errors.New("it does not say whether anything needs it")
	// errRunningUnknown is a mark that there is no second witness for.
	errRunningUnknown = errors.New("the installed version is not known, so its update may have started")
)

// judgeFolder reports whether nothing needs the staging directory dir. The doubt is
// why that cannot be told. An attempt's own is neither: that one is finished, or
// reported, elsewhere. running is the installed version.
func judgeFolder(dir, running string, trust securedir.Options) (disposable bool, doubt error) {
	folder, err := openPrivateDir(dir, trust)
	if err != nil {
		return false, err
	}
	defer folder.Close()
	if _, err = folder.Lstat(attemptName); !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	var a attempt
	if readMark(folder, disposableName, &a) == nil {
		err = a.startedBy(running)
		return err == nil, err
	}
	if err = readMark(folder, keepingName, &a); !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	// A run that was cut off before the mark was there had put nothing in it but perhaps
	// that the service was stopped before, which only matters with the mark.
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		name := entry.Name()
		early := name == askedName || strings.HasPrefix(name, "."+askedName+".tmp-") || strings.HasPrefix(name, "."+disposableName+".tmp-")
		if !entry.Type().IsRegular() || !early {
			return false, errUnmarked
		}
	}
	return true, nil
}

// startedBy is a second witness to a disposable mark: a power cut can take back the
// rename that started a, and a's release is installed by then. A mark without
// versions is emptyDisposable's own, on a folder that was being removed already.
func (a attempt) startedBy(running string) error {
	if a == (attempt{}) {
		return nil
	}
	running = strings.TrimPrefix(running, "v")
	if _, ok := parseVersion(running); !ok {
		return errRunningUnknown
	}
	if a.To == running {
		return fmt.Errorf("%s, which it is for, is installed, so its update may have started", a.To)
	}
	return nil
}

// removeDisposable removes the staging directory dir, which nothing needs any more.
// The mark that says so goes last, so a later run finishes a removal that is cut
// off. No link is followed.
func removeDisposable(dir string, trust securedir.Options) error {
	folder, err := openPrivateDir(dir, trust)
	if err != nil {
		return err
	}
	if err = emptyDisposable(folder); err != nil {
		return errors.Join(err, folder.Close())
	}
	// Windows removes no directory that is open. Remove takes only an empty one.
	return errors.Join(folder.Close(), os.Remove(dir))
}

func emptyDisposable(folder *os.Root) error {
	if err := patiently(func() error { return folder.Rename(attemptName, disposableName) }); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return err // the attempt's mark would go with the rest
		}
		if _, err = folder.Lstat(disposableName); errors.Is(err, fs.ErrNotExist) {
			// A full disk can refuse it, and the folder has to go all the same.
			_ = atomicfile.WriteFileIn(folder, disposableName, []byte(`{"from":"","to":""}`), 0o600)
		}
	}
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return err
	}
	var problems []error
	for _, entry := range entries {
		if entry.Name() != disposableName {
			problems = append(problems, folder.RemoveAll(entry.Name()))
		}
	}
	if err = errors.Join(problems...); err != nil {
		return err
	}
	// On the disk before the mark is gone, or what comes back has none.
	if err = syncDir(folder, "."); err != nil {
		return err
	}
	return folder.RemoveAll(disposableName)
}
