// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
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

// taken is what the place knows about the folders beside the data directory. Only
// root writes it.
type taken struct {
	// From is the release that made the folders taken last, so it keeps its files
	// beside the data directory.
	From string `json:"from,omitempty"`
	// Open says that From runs again since, because an update or a rollback went
	// back to it, and may have left another folder there.
	Open bool `json:"open,omitempty"`
}

// takeOldFolders moves them to the place, so that an update cut short by the
// version that made them is finished like any other. It runs under the run lock.
//
// It does this for the first run on a data directory, and again after that
// version was gone back to. A folder that turns up there otherwise is not from
// the last update. That can be any number of times, and every folder is judged
// anew.
func (u *Updater) takeOldFolders() error {
	if samePath(filepath.Dir(u.DataDir), u.place) {
		return nil
	}
	if err := u.settleAside(); err != nil {
		return err
	}
	old, err := u.oldFolders()
	if err != nil {
		return err
	}
	mark, again := u.takenBefore()
	take := u.takeable(old)
	if again && u.Running == "" {
		take = nil // there is no release to judge the folder against
	}
	for _, dir := range old {
		if !slices.Contains(take, dir) {
			u.leftAlone(dir)
			continue
		}
		// Known before the folder moves, or a cut in between would lose it.
		mark = taken{From: u.madeBy(dir), Open: true}
		if err = u.saveTaken(mark); err != nil {
			return err
		}
		if err = u.takeFolder(dir); err != nil {
			return fmt.Errorf("take the update's files from %s to %s: %w", dir, u.place, err)
		}
		u.step()
	}
	if again && len(take) == 0 && len(old) > 0 {
		return nil // the one that belongs here may be among those left
	}
	return u.saveTaken(taken{From: mark.From})
}

// takeable are those of the old folders that may go to the place now. After the
// first time none may while the place has something to finish itself, which comes
// first. An updater leaves one unfinished attempt at most, so two cannot both be
// from the last update, and neither is taken.
func (u *Updater) takeable(old []string) []string {
	take := slices.DeleteFunc(slices.Clone(old), func(dir string) bool { return !u.mayTake(dir) })
	if _, again := u.takenBefore(); !again {
		return take
	}
	if _, _, cut := u.cutShortUpdate(); cut || u.revertCutShort() {
		return nil
	}
	attempts := slices.DeleteFunc(slices.Clone(take), func(dir string) bool { return !u.cutShortIn(dir) })
	if len(attempts) > 1 {
		take = slices.DeleteFunc(take, func(dir string) bool { return slices.Contains(attempts, dir) })
	}
	return take
}

// leftAlone reports a folder that is not taken, and what can be done about it.
func (u *Updater) leftAlone(dir string) {
	u.log().Warn("an update's folder beside the data directory is left alone: it is not known to be from the last "+
		"update. If it is, move it to the place and run the update again",
		"event", "update.old_folder_ignored", "folder", dir, "place", u.place)
}

// cutShortAndLeft are the unfinished attempts beside the data directory that are
// not taken, so that nothing finishes them.
func (u *Updater) cutShortAndLeft() []string {
	old, err := u.oldFolders()
	if err != nil {
		return nil
	}
	take := u.takeable(old)
	return slices.DeleteFunc(old, func(dir string) bool { return !u.cutShortIn(dir) || slices.Contains(take, dir) })
}

// takenMark is the file in the place that holds [taken] for this data directory.
func (u *Updater) takenMark() string {
	id := sha256.Sum256([]byte(filepath.Clean(u.DataDir)))
	return filepath.Join(u.place, "."+u.Product.Name+"-taken-"+hex.EncodeToString(id[:8]))
}

// takenBefore reads the mark. One that cannot be read opens nothing.
func (u *Updater) takenBefore() (mark taken, found bool) {
	mark, found, err := u.readTaken()
	if err != nil {
		return taken{}, true
	}
	return mark, found
}

// readTaken is takenBefore with the reason why the mark cannot be read.
func (u *Updater) readTaken() (mark taken, found bool, err error) {
	if !exists(u.takenMark()) {
		return taken{}, false, nil
	}
	root, err := os.OpenRoot(u.place)
	if err != nil {
		return taken{}, false, err
	}
	defer root.Close()
	err = readMark(root, filepath.Base(u.takenMark()), &mark)
	return mark, err == nil, err
}

func (u *Updater) saveTaken(mark taken) error {
	if before, found := u.takenBefore(); found && before == mark {
		return nil
	}
	data, err := json.Marshal(mark)
	if err != nil {
		return err
	}
	if err = atomicfile.WriteFile(u.takenMark(), append(data, '\n'), 0o600); err != nil {
		return err
	}
	u.step()
	return nil
}

// wentBackTo lets the next run take a folder once more if version, which runs
// again, is the release that keeps its files beside the data directory. It comes
// before the update or rollback is closed: a run that finishes one that was cut
// short comes here again, and after the end a cut would lose it.
func (u *Updater) wentBackTo(version string) error {
	if mark, _ := u.takenBefore(); mark.From != version {
		return nil
	}
	return u.saveTaken(taken{From: version, Open: true})
}

// mayTake reports whether the old folder dir may still go to the place. It
// never replaces one that is there, unless that is only what a rollback left.
func (u *Updater) mayTake(dir string) bool {
	mark, found := u.takenBefore()
	to := filepath.Join(u.place, filepath.Base(dir))
	if found && !mark.Open || exists(to) && !u.usedUp(to) {
		return false
	}
	folder, err := u.openOldFolder(dir)
	if err != nil {
		return false
	}
	defer folder.Close()
	if u.ofThisRelease(folder, dir) != nil {
		return false
	}
	if !found {
		return true
	}
	// After going back, only the update from that release to the one that runs.
	from, to := u.updateIn(folder, dir)
	running := strings.TrimPrefix(u.Running, "v")
	return from == mark.From && from != to && (running == "" || running == to)
}

// usedUp reports whether dir is the rollback directory after a rollback, or
// without one. All it still says is which release automatic runs skip, and an
// update since then is the administrator's answer to that.
func (u *Updater) usedUp(dir string) bool {
	holds := func(name string) bool { return exists(filepath.Join(dir, name)) }
	if dir != u.rollbackDir() || !slices.ContainsFunc([]string{holdName, undoneFile, begunFile}, holds) {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, pointName))
	return errors.Is(err, fs.ErrNotExist)
}

// madeBy is the release whose updater made the old folder dir, or empty.
func (u *Updater) madeBy(dir string) string {
	folder, err := u.openOldFolder(dir)
	if err != nil {
		return ""
	}
	defer folder.Close()
	from, _ := u.updateIn(folder, dir)
	return from
}

// updateIn is the update that the old folder dir is from.
func (u *Updater) updateIn(folder *os.Root, dir string) (from, to string) {
	if filepath.Base(dir) == u.rollbackName() {
		var point RollbackPoint
		if readMark(folder, pointName, &point) != nil {
			return "", ""
		}
		return point.Version, point.ReplacedBy
	}
	var a attempt
	if readMark(folder, attemptName, &a) != nil {
		return "", ""
	}
	return a.From, a.To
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
	if u.usedUp(to) {
		if err = rename(to, u.aside()); err != nil {
			return err
		}
		u.step()
	}
	return errors.Join(u.moveFolder(folder, judged, dir, to), u.settleAside())
}

// aside is where a used-up rollback directory waits until the one that replaces
// it has arrived.
func (u *Updater) aside() string { return u.takenMark() + "-old" }

// settleAside ends that wait, also after a cut: the directory goes, or it goes
// back if nothing has taken its place.
func (u *Updater) settleAside() error {
	switch {
	case !exists(u.aside()):
		return nil
	case exists(u.rollbackDir()):
		u.step()
		return os.RemoveAll(u.aside())
	default:
		return rename(u.aside(), u.rollbackDir())
	}
}

func (u *Updater) moveFolder(folder *os.Root, judged fs.FileInfo, dir, to string) error {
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
	free, err := u.free(need)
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
