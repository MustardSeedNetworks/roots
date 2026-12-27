// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
)

// The staging directory and the rollback point hold the only whole copies of
// the state. They are kept where only root can change what is there, which is
// not always beside the data directory.

// findPlace settles which directory holds the state, u.DataDir, and which one both
// are kept in, u.place. Nothing that asks for any of them may run before it.
func (u *Updater) findPlace() error {
	folder, err := RealDataDir(u.DataDir)
	if err != nil {
		return err
	}
	if u.LockDir == u.DataDir {
		u.LockDir = folder
	}
	if folder != u.DataDir {
		u.link = u.DataDir
	}
	u.DataDir = folder
	place, err := workPlace(u.DataDir)
	if err != nil {
		return fmt.Errorf("find a place for the update's files: %w", err)
	}
	found, err := u.checkUnfinished(place)
	if err == nil && !found {
		err = u.checkBesideLink(place)
	}
	if err != nil {
		return err
	}
	kept, err := keptsettings.Folder(u.Product.WindowsService)
	if err != nil {
		return err
	}
	if kept != "" && !samePath(filepath.Dir(kept), place) {
		return fmt.Errorf("the unfinished update in %s is of another data directory than %s; run this command "+
			"without a data directory of its own", kept, u.DataDir)
	}
	u.place = place
	return nil
}

func samePath(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// How many copies of the state there can be at once beside the live one.
const (
	// One to go back to, one made ready to go live, and the one it replaces.
	updateCopies = 3
	// The one to go back to is there already. These are the one it replaces, one
	// made ready, and what the older release saved if that fails. BeforeForward
	// works on one more.
	rollbackCopies = 3
)

// checkRoom refuses, before anything is downloaded or stopped, an update or a
// rollback whose copies of the state would not fit with reserve bytes to spare. A
// rollback asks for none: its package is there already, and a disk that has filled
// up must not bar the way back.
func (u *Updater) checkRoom(copies, reserve uint64) error {
	size, err := stateSize(u.DataDir, u.Product.KeepOnRollback)
	if err != nil {
		return err
	}
	need := copies*size + reserve
	free, err := u.free(u.place, need)
	if err != nil {
		return err
	}
	if free < need {
		return fmt.Errorf("%w; nothing was changed", &NoRoomError{Place: u.place, Need: need, Free: free})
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
		if name == dataHeldName || slices.Contains(leaveOut, name) || !d.Type().IsRegular() {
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
