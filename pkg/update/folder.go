// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// folderName names, in the staging directory and in the rollback point that it
// becomes, the data directory both are of, when a link led there. Without a link there
// is no such file. It is one of its own: a release that does not know a field in
// attemptName would pass over the whole attempt.
const folderName = "data-folder.json"

type dataFolder struct {
	Path string `json:"path"`
}

// errOtherFolder refuses to go on with an update or a rollback on another data
// directory than the one it is of.
var errOtherFolder = errors.New("it is of another data folder")

// recordFolder writes folderName into dir. It is on the disk when this returns.
func (u *Updater) recordFolder(dir string) error {
	if err := writePrivate(filepath.Join(dir, folderName), dataFolder{Path: u.DataDir}); err != nil {
		return err
	}
	return syncDirs(dir)
}

// checkUnfinished refuses, with [errOtherFolder], a data directory that is not the one of
// an update or a rollback that was cut short in place. With a link that leads elsewhere
// since then, finishing it would replace the wrong data. found says that there is one.
func (u *Updater) checkUnfinished(place string) (found bool, err error) {
	entries, _ := os.ReadDir(place) // whoever needs what is in there says so
	for _, entry := range entries {
		isPoint := entry.Name() == u.rollbackName()
		if !entry.IsDir() || !isPoint && !strings.HasPrefix(entry.Name(), u.stagingPrefix()) {
			continue
		}
		dir := filepath.Join(place, entry.Name())
		folder, err := openPrivateDir(dir, u.DataDirTrust)
		if err != nil {
			continue // it is not the updater's own, or its own report is due: see damaged
		}
		open := has(folder, attemptName) || has(folder, keepingName) && !has(folder, disposableName)
		if isPoint && !open {
			begun, readErr := revertBegun(folder)
			open = readErr == nil && begun // one that cannot be read is reported as damaged
		}
		if open {
			found = true
			err = u.checkFolder(folder, u.Product.runUpdate())
		}
		if err = errors.Join(err, folder.Close()); err != nil {
			return true, fmt.Errorf("the unfinished update in %s cannot be finished: %w", dir, err)
		}
	}
	return found, nil
}

// checkBesideLink is checkUnfinished where the updater worked while the folder itself was
// in the link's place: somebody may have moved it since, and put the link there. An update
// of another installation can lie there too, so this one's data has to say that an update
// or a rollback is under way. That is so from before anything is installed or replaced.
func (u *Updater) checkBesideLink(place string) error {
	if u.link == "" || !serviceSeesUpdate(u.DataDir) && !u.mixed() && !exists(filepath.Join(u.DataDir, LiveName)) {
		return nil
	}
	link, err := filepath.Abs(u.link)
	if err != nil {
		return err
	}
	// Where the updater finds no place to work it has left nothing either.
	if beside, placeErr := workPlace(link); placeErr == nil && !samePath(beside, place) {
		_, err = u.checkUnfinished(beside)
	}
	return err
}

// checkPointFolder is [Updater.checkFolder] for the rollback point.
func (u *Updater) checkPointFolder() error {
	folder, err := openPrivateDir(u.rollbackDir(), u.DataDirTrust)
	if err != nil {
		return err
	}
	if u.link != "" && !has(folder, folderName) {
		err = fmt.Errorf("%w: it was kept when %s was no link, and is of the folder that was there then. "+
			"Nothing was changed. The next update replaces it", errOtherFolder, u.link)
	} else {
		err = u.checkFolder(folder, "ask for the rollback again")
	}
	return errors.Join(err, folder.Close())
}

// checkFolder refuses, with [errOtherFolder], to use the open directory of an update
// on other data than its own. The message ends with what to do then.
func (u *Updater) checkFolder(folder *os.Root, then string) error {
	var own dataFolder
	found, err := readIn(folder, folderName, &own)
	if err == nil && !found {
		if u.link == "" {
			return nil
		}
		return fmt.Errorf("%w: when it began, %s was no link, and now it leads to %s. Nothing was changed. "+
			"Put the folder back in place of the link, then %s", errOtherFolder, u.link, u.DataDir, then)
	}
	if err == nil && !filepath.IsAbs(own.Path) {
		err = errors.New("it names no folder")
	}
	same := false
	if err == nil {
		same, err = securedir.SameFile(own.Path, u.DataDir)
	}
	if err != nil {
		line, lineErr := json.Marshal(dataFolder{Path: u.DataDir})
		return errors.Join(fmt.Errorf("%w, or that cannot be told: %s: %w. Nothing was changed. "+
			"If you know that it is of %s, write this line into that file in place of what is there, then %s:\n%s",
			errOtherFolder, filepath.Join(folder.Name(), folderName), err, u.DataDir, then, line), lineErr)
	}
	if !same {
		return fmt.Errorf("%w: it is of %s, and the data folder is %s now. Nothing was changed. "+
			"Make the data folder, or the link in its place, lead to %s again, then %s",
			errOtherFolder, own.Path, u.DataDir, own.Path, then)
	}
	return nil
}
