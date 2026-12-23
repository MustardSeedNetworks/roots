// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
)

// The staging directory and the rollback point hold the only whole copies of
// the state. They are kept where only root can change what is there, which is
// not always beside the data directory.

// findPlace settles which directory both are kept in, u.place. Nothing that asks
// for either may run before it.
func (u *Updater) findPlace() error {
	place, err := workPlace(u.DataDir)
	if err != nil {
		return fmt.Errorf("find a place for the update's files: %w", err)
	}
	u.place = place
	return nil
}

// oldFolders are the rollback point and the marked attempt beside the data
// directory, where 0.76.0 kept them, when that is not the place for them. A
// staging directory without a mark is left alone: nothing can finish it, and it
// may hold a copy of the data somebody wants.
func (u *Updater) oldFolders() ([]string, error) {
	old := filepath.Dir(u.DataDir)
	if samePath(old, u.place) {
		return nil, nil
	}
	entries, err := os.ReadDir(old)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("look for an earlier update's files: %w", err)
	}
	var found []string
	for _, entry := range entries {
		dir := filepath.Join(old, entry.Name())
		if folder, err := u.openOldFolder(dir); err == nil {
			_ = folder.Close()
			found = append(found, dir)
		}
	}
	return found, nil
}

// openOldFolder opens dir if it is one of those.
func (u *Updater) openOldFolder(dir string) (*os.Root, error) {
	name := filepath.Base(dir)
	if name != u.rollbackName() && !strings.HasPrefix(name, u.stagingPrefix()) {
		return nil, fs.ErrNotExist
	}
	folder, err := openPrivateDir(dir, u.DataDirTrust)
	if err != nil {
		return nil, err
	}
	if name != u.rollbackName() {
		var a attempt
		if err = readMark(folder, attemptName, &a); err != nil {
			return nil, errors.Join(err, folder.Close())
		}
	}
	return folder, nil
}

// takeOldFolders moves them to the place, so that an update cut short by the
// version that made them is finished like any other. It runs under the run lock,
// and does this once for a data directory: a folder that turns up there later is
// not from the last update.
func (u *Updater) takeOldFolders() error {
	if samePath(filepath.Dir(u.DataDir), u.place) {
		return nil
	}
	old, err := u.oldFolders()
	if err != nil {
		return err
	}
	for _, dir := range old {
		if !u.mayTake(dir) {
			u.log().Warn("an update's folder beside the data directory is left alone: it is from before the files moved, "+
				"or not of the installed release", "event", "update.old_folder_ignored", "folder", dir, "place", u.place)
			continue
		}
		if err := u.takeFolder(dir); err != nil {
			return fmt.Errorf("take the update's files from %s to %s: %w", dir, u.place, err)
		}
		u.step()
	}
	if exists(u.takenMark()) {
		return nil
	}
	if err := atomicfile.WriteFile(u.takenMark(), []byte("{}\n"), 0o600); err != nil {
		return err
	}
	u.step()
	return nil
}

// takenMark is the file in the place that says old folders were taken for this
// data directory.
func (u *Updater) takenMark() string {
	id := sha256.Sum256([]byte(filepath.Clean(u.DataDir)))
	return filepath.Join(u.place, "."+u.Product.Name+"-taken-"+hex.EncodeToString(id[:8]))
}

// mayTake reports whether the old folder dir may still go to the place. It
// never replaces one that is there.
func (u *Updater) mayTake(dir string) bool {
	if exists(u.takenMark()) || exists(filepath.Join(u.place, filepath.Base(dir))) {
		return false
	}
	folder, err := u.openOldFolder(dir)
	if err != nil {
		return false
	}
	defer folder.Close()
	return u.ofThisRelease(folder, dir) == nil
}

// errOtherRelease is a folder that has nothing to do with the running release.
var errOtherRelease = errors.New("it is not from an update of the installed release")

// ofThisRelease refuses a folder of an update that the running release was not
// part of. The first take-over has nothing else to tell the last update's folder
// from one that was kept aside. A caller that does not know the release accepts
// any.
func (u *Updater) ofThisRelease(folder *os.Root, dir string) error {
	running := strings.TrimPrefix(u.Running, "v")
	if running == "" {
		return nil
	}
	if filepath.Base(dir) == u.rollbackName() {
		var point RollbackPoint
		if err := readMark(folder, pointName, &point); err != nil {
			return err
		}
		if point.ReplacedBy != running {
			return errOtherRelease
		}
		return nil
	}
	var a attempt
	if err := readMark(folder, attemptName, &a); err != nil {
		return err
	}
	if a.From != running && a.To != running {
		return errOtherRelease
	}
	return nil
}

// takeFolder takes one. What was opened and judged is what has to arrive.
func (u *Updater) takeFolder(dir string) error {
	folder, err := u.openOldFolder(dir)
	if err != nil {
		return err
	}
	defer folder.Close()
	if err = u.ofThisRelease(folder, dir); err != nil {
		return err
	}
	judged, err := folder.Stat(".")
	if err != nil {
		return err
	}
	to := filepath.Join(u.place, filepath.Base(dir))
	if rename(dir, to) != nil {
		return u.carryFolder(folder, dir, to)
	}
	arrived, err := os.Lstat(to)
	if err == nil && !os.SameFile(judged, arrived) {
		err = errors.Join(errReplaced, os.RemoveAll(to))
	}
	return err
}

// errReplaced is another directory under the name of one that was judged.
var errReplaced = errors.New("it was replaced meanwhile")

// carryFolder is rename for a place on another file system. It copies the open
// folder, and under its own name the copy is whole.
func (u *Updater) carryFolder(folder *os.Root, dir, to string) error {
	partial := filepath.Join(u.place, "."+u.Product.Name+"-moving")
	err := os.RemoveAll(partial)
	if err == nil {
		err = copyOpenedTree(folder, partial, func(string) bool { return false }, u.step)
	}
	if err == nil {
		err = rename(partial, to)
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(partial))
	}
	return errors.Join(syncDirs(u.place), os.RemoveAll(dir))
}

func samePath(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// checkRoom refuses an update whose copies of the state would not fit: one to
// go back to, and one made ready to go live. A place on the data directory's
// own file system is not asked, as the state is there already and swaps.
func (u *Updater) checkRoom() error {
	room, separate, err := roomApart(u.place, u.DataDir)
	if err != nil || !separate {
		return err
	}
	size, err := stateSize(u.DataDir, u.Product.KeepOnRollback)
	if err != nil {
		return err
	}
	const copies, megabyte = 2, 1 << 20
	if need := copies * size; room < need {
		return fmt.Errorf("%s has %d MB free and the update needs %d MB there, for copies of the data to go back to",
			u.place, room/megabyte, need/megabyte+1)
	}
	return nil
}

// stateSize is what CopyState would copy.
func stateSize(dataDir string, leaveOut []string) (uint64, error) {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	var size uint64
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if slices.Contains(leaveOut, name) && d.IsDir() {
			return fs.SkipDir
		}
		if slices.Contains(leaveOut, name) || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err == nil {
			size += uint64(max(info.Size(), 0))
		}
		return err
	})
	return size, err
}
