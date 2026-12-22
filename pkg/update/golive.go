// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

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

// LiveName is in the data directory from the moment a rollback replaced its
// entries until the rollback is over, and says which state they are. It goes
// live with them, so it can be relied on unless MixedName is there too.
const LiveName = "update-live.json"

// The states LiveName tells apart.
const (
	liveOlder = "older" // what the rollback put back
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
func CheckState(p Product, dataDir string) error {
	_, err := os.Lstat(filepath.Join(dataDir, MixedName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: run `sudo %s update` to finish it, then start the service", ErrStateMixed, p.Name)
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
	copied, from, to, mark string, adapt func(prepared string, again, whole bool) error,
) error {
	again := exists(copied + begunSuffix)
	whole := !exists(filepath.Join(u.DataDir, MixedName))
	if err := atomicfile.WriteFile(copied+begunSuffix, []byte("{}\n"), 0o600); err != nil {
		return err
	}
	u.step()
	// Only now: a status that says so has to find something to finish.
	if err := u.saveUnsettled(from, to); err != nil {
		return err
	}
	prepared, replaced := copied+preparedSuffix, copied+replacedSuffix
	if err := errors.Join(os.RemoveAll(prepared), os.RemoveAll(replaced)); err != nil {
		return err
	}
	// A copy an older version took may still hold a kept entry.
	if err := copyTree(copied, prepared, u.stays, u.step); err != nil {
		return err
	}
	if adapt != nil {
		if err := adapt(prepared, again, whole); err != nil {
			return err
		}
		u.step()
		if err := flushInstalled(u.DataDir); err != nil {
			return err
		}
	}
	if mark != "" {
		if err := markLive(prepared, mark); err != nil {
			return err
		}
	}
	if u.oneByOne || u.swapWhole(prepared) != nil {
		if err := u.swapEntries(prepared, replaced); err != nil {
			return err
		}
	}
	return errors.Join(os.RemoveAll(prepared), os.RemoveAll(replaced))
}

// liveState is the state LiveName names, or nothing while the entries are of
// two versions or no rollback has replaced them.
func (u *Updater) liveState() string {
	if exists(filepath.Join(u.DataDir, MixedName)) {
		return ""
	}
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return ""
	}
	defer data.Close()
	raw, err := data.ReadFile(LiveName)
	var mark liveMark
	if err != nil || json.Unmarshal(raw, &mark) != nil {
		return ""
	}
	return mark.State
}

// markLive adds LiveName to a state that is about to go live.
func markLive(prepared, state string) error {
	raw, err := json.Marshal(liveMark{State: state})
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(prepared, LiveName), append(raw, '\n'), 0o600)
}

// unmarkLive removes LiveName. One that is left over does no harm: the next
// rollback removes it before it starts.
func (u *Updater) unmarkLive() error {
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	if err = data.Remove(LiveName); errors.Is(err, fs.ErrNotExist) {
		return nil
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
		info, statErr := live.Lstat(top)
		return top == RunLockName || top == MixedName || !u.stays(top) || statErr != nil || isLink(info.Mode())
	}, func() {})
	if err != nil {
		return err
	}
	if err = exchangeDirs(prepared, u.DataDir); err != nil {
		return err
	}
	u.step()
	return nil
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
	if err = os.Mkdir(replaced, 0o700); err != nil {
		return err
	}
	if err = atomicfile.WriteFileIn(live, MixedName, []byte("{}\n"), 0o644); err != nil {
		return err
	}
	u.step()
	entries, err := fs.ReadDir(ready.FS(), ".")
	if err != nil {
		return err
	}
	current, err := fs.ReadDir(live.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range current {
		name := entry.Name()
		// A link where a kept entry belongs is not that entry.
		if leftAlone(name) || u.stays(name) && !isLink(entry.Type()) {
			continue
		}
		if os.Rename(filepath.Join(u.DataDir, name), filepath.Join(replaced, name)) != nil {
			// The data directory is a file system of its own.
			if err = live.RemoveAll(name); err != nil {
				return err
			}
		}
		u.step()
	}
	for _, entry := range entries {
		name := entry.Name()
		if os.Rename(filepath.Join(prepared, name), filepath.Join(u.DataDir, name)) != nil {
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
