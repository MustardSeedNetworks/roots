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
	"runtime"
	"slices"
	"strings"

	"github.com/MustardSeedNetworks/roots/internal/regularfile"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
)

// Putting a state copy back replaces the data directory of a service that the
// host starts again after a power failure, whatever the verb was doing. So the
// state is made ready beside the live one, and then goes live in one step: the
// two directories change places. Where that cannot be done (Windows, a data
// directory that is a file system of its own or has access rules of its own)
// the entries are moved one by one, and MixedName is there while they are.

// MixedName is in the data directory while its entries are being replaced one
// by one. A service that finds it must not start ([CheckState]).
const MixedName = "update-mixed.json"

// LiveName is in the data directory from the moment a rollback, or the undoing of
// an update, replaced its entries until that is over, and says which state they are. It goes
// live with them, so it can be relied on unless MixedName is there too.
const LiveName = "update-live.json"

// The states LiveName tells apart.
const (
	liveOlder = "older" // what the rollback or the undoing put back
	liveNewer = "newer" // what went back on when the rollback failed
)

type liveMark struct {
	State string `json:"state"`
}

const (
	// begunSuffix marks, beside a copy, that putting it back has begun.
	begunSuffix = ".restoring"
	// preparedSuffix names, beside a copy, the state made ready to go live.
	preparedSuffix = ".prepared"
	// replacedSuffix names, beside a copy, what was live.
	replacedSuffix = ".replaced"
)

// ErrStateMixed reports a data directory that an update was replacing when it
// was cut off: it holds entries of two versions, or lacks some.
var ErrStateMixed = errors.New("an update was cut off while it was replacing the data")

// CheckState is for a product's service to call before it opens or creates
// anything in dataDir. On an error it must not start: it would work on the data
// of two versions, or take a directory with entries missing for a new install.
// The error names the command that finishes the update.
//
// The service takes its instance lock first. An updater that is about to replace the data
// looks for a holder after it has made CheckState refuse, so a process that has passed
// here without the lock could still open them.
func CheckState(p Product, dataDir string) error {
	noteMark(dataDir)
	_, err := os.Lstat(filepath.Join(dataDir, MixedName))
	if errors.Is(err, fs.ErrNotExist) {
		_, err = os.Lstat(filepath.Join(dataDir, undoingName))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: %s to finish it, then start the service", ErrStateMixed, p.runUpdate())
}

// runUpdate tells an administrator how to run the product's update.
func (p Product) runUpdate() string {
	if runtime.GOOS == "windows" {
		return "run `" + p.Name + " update` in PowerShell as administrator"
	}
	return "run `sudo " + p.Name + " update`"
}

// mixed reports a data directory whose entries were being replaced.
func (u *Updater) mixed() bool { return exists(filepath.Join(u.DataDir, MixedName)) }

// mixedWithoutFolder tells an administrator how to go on where the verb cannot.
func (u *Updater) mixedWithoutFolder() error {
	return fmt.Errorf("%w, and the folder to finish it from is not in %s. If the log names a folder that was left alone "+
		"(event=update.old_folder_ignored) and it is the last update's, move it there and run this again. Otherwise check that "+
		"the data in %s is complete, or restore a backup of it; then remove %s and run this again",
		ErrStateMixed, u.place, u.DataDir, filepath.Join(u.DataDir, MixedName))
}

// leftAlone reports whether a restore never touches name: the update's own
// lock, choice and status, the offer to roll back, which a rollback that was
// cut short still needs, and the mark of a data directory it is replacing.
func leftAlone(name string) bool {
	switch name {
	case RunLockName, SettingsName, StatusName, RollbackName, MixedName:
		return true
	}
	return false
}

// restoreState puts the copy taken by CopyState back in the data directory,
// except for what the product keeps. adapt, when there is one, changes the
// state while it is made ready; whole says that the live state is of one
// version, so that an attempt after one that was cut short may read it too.
// from and to are the releases the status names, and mark is what LiveName
// will say, if anything.
//
// The copy itself stays whole for the caller to remove, so an attempt that was
// cut short is run again from the start. It must not pick up where it stopped:
// the service may have changed what was already back.
func (u *Updater) restoreState(
	ctx context.Context, copied, from, to, mark string, adapt func(prepared string, again, whole bool) error,
) (err error) {
	defer func() {
		if err != nil && !u.mixed() {
			err = errors.Join(err, u.giveMarkBack())
		}
	}()
	// On a full disk not even the next mark can be written without it.
	u.giveRoomBack(filepath.Dir(copied))
	u.step()
	again := exists(copied + begunSuffix)
	whole := !u.mixed()
	if !again {
		// Its time says when the data was first replaced.
		if err := atomicfile.WriteFile(copied+begunSuffix, []byte("{}\n"), 0o600); err != nil {
			return err
		}
		u.step()
	}
	// Only now: a status that says so has to find something to finish.
	if err := u.saveUnsettled(from, to); err != nil {
		return err
	}
	prepared, replaced := copied+preparedSuffix, copied+replacedSuffix
	if err := errors.Join(os.RemoveAll(prepared), os.RemoveAll(replaced)); err != nil {
		return err
	}
	// A copy an older version took may still hold a kept entry.
	skip := func(name string) bool {
		return u.stays(name) || name == undoRoomName || name == noRoomName || name == roomAskedName
	}
	if err := copyTree(copied, prepared, skip, u.step); err != nil {
		return err
	}
	if u.unkept || !whole { // nothing to fall back on
		log := u.log().With("folder", prepared)
		log.Info("comparing the older data with its copy before they go back; this can take a while",
			"event", "update.compare_started")
		err := sameFiles(copied, prepared, skip)
		log.Info("the older data were compared", "event", "update.compare_ended", "error", err)
		if err != nil {
			return fmt.Errorf("the data is not replaced, because what goes back is not whole: %w", err)
		}
	}
	if adapt != nil {
		if err := adapt(prepared, again, whole); err != nil {
			return err
		}
		u.step()
		if err := u.flushInstalled(prepared); err != nil {
			return err
		}
	}
	if mark != "" {
		if err := markLive(prepared, mark); err != nil {
			return err
		}
	}
	if whole {
		if err := u.takeData(ctx, filepath.Dir(copied)); err != nil {
			return err
		}
	}
	if err := u.swap(prepared, replaced); err != nil {
		return err
	}
	return errors.Join(os.RemoveAll(prepared), os.RemoveAll(replaced))
}

// swap puts the state in prepared in the place of the live one.
func (u *Updater) swap(prepared, replaced string) error {
	if err := u.swapWhole(prepared); err != nil {
		u.log().Info("the data directory cannot be swapped in one step; moving its entries",
			"event", "update.state_moved_by_entry", "reason", err)
		return u.swapEntries(prepared, replaced)
	}
	return nil
}

// liveState is the state LiveName names, or nothing while the entries are of
// two versions or no rollback has replaced them.
func (u *Updater) liveState() string {
	if u.mixed() {
		return ""
	}
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return ""
	}
	defer data.Close()
	raw, err := regularfile.Read(data, LiveName, maxFileBytes)
	var mark liveMark
	// A newer release may have put more in it, and the older one reads it too.
	if err != nil || json.Unmarshal(raw, &mark) != nil {
		return ""
	}
	return mark.State
}

// liveUnread reports a LiveName that is there and does not say which state is live.
func (u *Updater) liveUnread() bool {
	return !u.mixed() && u.liveState() == "" && exists(filepath.Join(u.DataDir, LiveName))
}

// markLive adds LiveName to a state that is about to go live.
func markLive(prepared, state string) error {
	raw, err := json.Marshal(liveMark{State: state})
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(prepared, LiveName), append(raw, '\n'), 0o600)
}

// unmarkLive removes what an attempt leaves in the live data for a release that
// starts: LiveName, and the word about the room to undo it, which would hold for a
// release that is installed by hand later.
func (u *Updater) unmarkLive() error {
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	err = handMarkOver(data)
	for _, name := range []string{LiveName, undoRoomName, noRoomName, roomAskedName, dataHeldName} {
		if gone := data.Remove(name); !errors.Is(gone, fs.ErrNotExist) {
			err = errors.Join(err, gone)
		}
	}
	return err
}

// stays reports whether an entry of the data directory is not a restore's to
// replace.
func (u *Updater) stays(name string) bool {
	return leftAlone(name) || slices.Contains(u.Product.KeepOnRollback, name)
}

// copyTree copies the directory src to dst, which must not exist.
func copyTree(src, dst string, skip func(name string) bool, step func()) error {
	from, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer from.Close()
	return copyOpenedTree(from, dst, skip, step)
}

func copyOpenedTree(from *os.Root, dst string, skip func(name string) bool, step func()) error {
	info, err := from.Lstat(".")
	if err != nil {
		return err
	}
	if err = makeStateDir(from, dst, info.Mode().Perm()); err != nil {
		return err
	}
	to, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer to.Close()
	return copyEntries(from, to, skip, step)
}

// swapWhole makes prepared the data directory in one step. What stays goes
// into prepared first; the service is stopped, so nothing changes it
// meanwhile. An error means that the data directory is as it was.
func (u *Updater) swapWhole(prepared string) error {
	if u.oneByOne {
		return errors.ErrUnsupported
	}
	live, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer live.Close()
	ready, err := os.OpenRoot(prepared)
	if err != nil {
		return err
	}
	defer ready.Close()
	if err = swappable(live); err != nil {
		return err
	}
	// The verb holds the lock on this very file, and the service must find it
	// held: a copy would be another lock.
	if err = linkEntry(live, ready, RunLockName); err != nil {
		return err
	}
	err = copyEntries(live, ready, func(name string) bool {
		top, _, _ := strings.Cut(name, "/")
		if top == "." {
			return false
		}
		return top == RunLockName || top == MixedName || !u.stays(top)
	}, func() {})
	if err != nil {
		// Moving the entries one by one leaves these in place. On a full disk it needs their room.
		return errors.Join(err, u.dropStaying(ready))
	}
	if u.noExchange {
		return errors.ErrUnsupported
	}
	if err = exchangeDirs(prepared, u.DataDir); err != nil {
		return err
	}
	u.step()
	return nil
}

// dropStaying removes from ready the copies of what stays in the data directory.
func (u *Updater) dropStaying(ready *os.Root) error {
	entries, err := fs.ReadDir(ready.FS(), ".")
	for _, entry := range entries {
		if u.stays(entry.Name()) {
			err = errors.Join(err, ready.RemoveAll(entry.Name()))
		}
	}
	return err
}

// swapEntries makes the entries of prepared those of the data directory by
// renaming them one by one. The mark goes in before the first change and out
// after the last, both on the disk before the next step.
func (u *Updater) swapEntries(prepared, replaced string) error {
	live, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer live.Close()
	ready, err := os.OpenRoot(prepared)
	if err != nil {
		return err
	}
	defer ready.Close()
	incoming, outgoing, err := u.plannedMoves(ready, live)
	if err != nil {
		return err
	}
	if err = os.Mkdir(replaced, 0o700); err != nil {
		return err
	}
	if err = atomicfile.WriteFileIn(live, MixedName, []byte("{}\n"), 0o644); err != nil {
		return err
	}
	u.step()
	for _, name := range outgoing {
		if rename(filepath.Join(u.DataDir, name), filepath.Join(replaced, name)) != nil {
			// The data directory is a file system of its own.
			if err = live.RemoveAll(name); err != nil {
				return err
			}
		}
		u.step()
	}
	for _, name := range incoming {
		if rename(filepath.Join(prepared, name), filepath.Join(u.DataDir, name)) != nil {
			err = copyEntries(ready, live, func(path string) bool {
				return path != "." && path != name && !strings.HasPrefix(path, name+"/")
			}, func() {})
			if err != nil {
				return err
			}
		}
		u.step()
	}
	if err = syncDir(live, "."); err != nil {
		return err
	}
	if err = live.Remove(MixedName); err != nil {
		return err
	}
	u.step()
	return syncDir(live, ".")
}

// plannedMoves names the entries that swapEntries moves out of the data
// directory and those of ready it moves in. It is an error, while nothing has
// been changed, if one of those would meet an entry that is still there.
func (u *Updater) plannedMoves(ready, live *os.Root) (incoming, outgoing []string, err error) {
	current, err := fs.ReadDir(live.FS(), ".")
	if err != nil {
		return nil, nil, err
	}
	for _, entry := range current {
		if name := entry.Name(); !u.stays(name) {
			outgoing = append(outgoing, name)
		}
	}
	entries, err := fs.ReadDir(ready.FS(), ".")
	if err != nil {
		return nil, nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if u.stays(name) {
			// It is still in the data directory. This is the copy swapWhole made
			// before the swap failed.
			continue
		}
		if _, statErr := live.Lstat(name); statErr == nil && !slices.Contains(outgoing, name) {
			return nil, nil, fmt.Errorf("%s in the data directory would be in the way of the entry to restore", name)
		}
		incoming = append(incoming, name)
	}
	return incoming, outgoing, nil
}
