// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// The state copy makes a database migration by the new version undoable
// along with the binary (niac-go#2092). It is taken with the service stopped
// and lives beside the data directory. The instance lock is left out of the copy, because a daemon
// holds it (a held lock cannot be read on Windows). The run lock is left out both ways: the update holds it
// on the open file, and swapping the file underneath would let the restarted
// daemon lock a different inode. Every path is resolved through an os.Root,
// so a symlink in the data directory is copied as a link and never followed
// out of it.

// CopyState copies the data directory src to dst, which must not exist,
// keeping modes, ownership, access control and symlinks. The entries of src
// named in leaveOut are not copied ([Product.KeepOnRollback]); one that is a
// link is refused.
func CopyState(src, dst string, leaveOut ...string) error {
	srcRoot, err := OpenDataDir(src)
	if err != nil {
		return err
	}
	defer srcRoot.Close()
	info, err := srcRoot.Lstat(".")
	if err != nil {
		return err
	}
	for _, name := range leaveOut {
		if entry, statErr := srcRoot.Lstat(name); statErr == nil && isLink(entry.Mode()) {
			return fmt.Errorf("%s in the data directory is a link, not the product's own file", name)
		}
	}
	if err = makeStateDir(srcRoot, dst, info.Mode().Perm()); err != nil {
		return err
	}
	dstRoot, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer dstRoot.Close()
	return copyEntries(srcRoot, dstRoot, func(name string) bool {
		return name == RunLockName || slices.Contains(leaveOut, name)
	}, func() {})
}

// copyEntries copies everything in src into dst except the top-level entries
// skip names and the instance lock. step is called after each entry. The copy
// is on the disk when it returns: what is marked next, which is, says that the
// copy can be relied on after a power cut.
func copyEntries(src, dst *os.Root, skip func(name string) bool, step func()) error {
	dirs := []string{"."}
	err := fs.WalkDir(src.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == instance.LockFileName || skip(name) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		entry, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		var copyErr error
		switch mode := entry.Mode(); {
		case name == ".":
		case mode.IsDir():
			copyErr = dst.Mkdir(name, mode.Perm())
			dirs = append(dirs, name)
		case mode&fs.ModeSymlink != 0:
			var link string
			if link, copyErr = src.Readlink(name); copyErr == nil {
				copyErr = dst.Symlink(link, name)
			}
		case mode.IsRegular():
			copyErr = copyFile(src, dst, name, mode.Perm())
		default:
			return nil // sockets and FIFOs belong to a running daemon, which is stopped
		}
		if copyErr == nil {
			copyErr = copyAccess(src, dst, name, entry)
		}
		if copyErr == nil {
			step()
		}
		return copyErr
	})
	for _, name := range slices.Backward(dirs) {
		if err == nil {
			err = syncDir(dst, name)
		}
	}
	return err
}

func copyFile(src, dst *os.Root, name string, perm fs.FileMode) error {
	in, err := securedir.OpenForBackup(src, name)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := dst.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}

// begunSuffix marks, beside a copy, that putting it back has begun.
const begunSuffix = ".restoring"

// leftAlone reports whether a restore never touches name: the update's own
// lock, choice and status, and the offer to roll back, which a rollback that
// was cut short still needs.
func leftAlone(name string) bool {
	return name == RunLockName || name == SettingsName || name == StatusName || name == RollbackName
}

// restoreState puts the copy taken by CopyState back in dataDir, except for
// the names in keep, which stay as they are. step is called after every
// change.
//
// The copy is copied back, not moved, and stays whole for the caller to
// remove. A restore that was cut short, by a power failure say, is then run
// again from the start. It must not pick up where it stopped: the service may
// have started meanwhile and changed what was already back.
func restoreState(dataDir, copied string, keep []string, step func()) error {
	saved, err := os.OpenRoot(copied)
	if err != nil {
		return err
	}
	defer saved.Close()
	data, err := OpenDataDir(dataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	if err = atomicfile.WriteFile(copied+begunSuffix, []byte("{}\n"), 0o600); err != nil {
		return err
	}
	step()
	current, err := fs.ReadDir(data.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range current {
		name := entry.Name()
		// A link where a kept entry belongs is not that entry.
		if leftAlone(name) || slices.Contains(keep, name) && !isLink(entry.Type()) {
			continue
		}
		if err = data.RemoveAll(name); err != nil {
			return err
		}
		step()
	}
	// A copy an older version took may still hold a kept entry.
	return copyEntries(saved, data, func(name string) bool {
		return leftAlone(name) || slices.Contains(keep, name)
	}, step)
}

// isLink reports a symbolic link or, on Windows, any other reparse point.
func isLink(mode fs.FileMode) bool { return mode&(fs.ModeSymlink|fs.ModeIrregular) != 0 }
