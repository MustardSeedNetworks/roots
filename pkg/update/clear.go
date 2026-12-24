// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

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
// caller holds [Updater.holdRunning], so no run is using any of them.
func (u *Updater) clearDisposable() {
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
		disposable, doubt := judgeFolder(dir, u.DataDirTrust)
		if doubt != nil {
			u.log().Warn("an earlier update left a folder that may hold the only whole copy of the data; "+
				"if the product runs and nobody needs what is in it, delete it",
				"event", "update.leftover_kept", "folder", dir, "reason", doubt)
		}
		if !disposable {
			continue
		}
		if err = removeDisposable(dir, u.DataDirTrust); err != nil {
			u.log().Warn("what an earlier update left could not be removed",
				"event", "update.leftover_not_removed", "folder", dir, "error", err)
			continue
		}
		u.log().Info("removed what an earlier update left", "event", "update.leftover_removed", "folder", dir)
	}
}

// errUnmarked is a folder that does not say whether it is needed.
var errUnmarked = errors.New("it does not say whether anything needs it")

// judgeFolder reports whether nothing needs the staging directory dir. The doubt is
// why that cannot be told. An attempt's own is neither: that one is finished, or
// reported, elsewhere.
func judgeFolder(dir string, trust securedir.Options) (disposable bool, doubt error) {
	folder, err := openPrivateDir(dir, trust)
	if err != nil {
		return false, err
	}
	defer folder.Close()
	if _, err = folder.Lstat(attemptName); !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if readMark(folder, disposableName, new(attempt)) == nil {
		return true, nil
	}
	// A run that was cut off before the mark was there had put nothing else in it.
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), "."+disposableName+".tmp-") {
			return false, errUnmarked
		}
	}
	return true, nil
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
	// Without the mark, which a full disk can refuse, the folder has to go all the same.
	if err := folder.Rename(attemptName, disposableName); errors.Is(err, fs.ErrNotExist) {
		if _, err = folder.Lstat(disposableName); errors.Is(err, fs.ErrNotExist) {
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
