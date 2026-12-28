// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"

	"github.com/MustardSeedNetworks/roots/internal/flush"
	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/internal/regularfile"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// The state copy makes a database migration by the new version undoable
// along with the binary (niac-go#2092). It is taken with the service stopped
// and lives in the verb's own place ([workPlace]). The instance lock is left out of the copy, because a daemon
// holds it (a held lock cannot be read on Windows). The run lock is left out both ways: the update holds it
// on the open file, and swapping the file underneath would let the restarted
// daemon lock a different inode. Every path is resolved through an os.Root,
// so a symlink in the data directory is copied as a link and never followed
// out of it.

// CopyState copies the data directory src to dst, which must not exist,
// keeping modes, ownership, access control and symlinks. The entries of src
// named in leaveOut are not copied ([Product.KeepOnRollback]).
func CopyState(src, dst string, leaveOut ...string) error {
	return copyState(src, dst, leaveOut, func() {})
}

// copyState calls step after each entry.
func copyState(src, dst string, leaveOut []string, step func()) error {
	srcRoot, err := OpenDataDir(src)
	if err != nil {
		return err
	}
	defer srcRoot.Close()
	info, err := srcRoot.Lstat(".")
	if err != nil {
		return err
	}
	if err = makeStateDir(srcRoot, dst, info.Mode().Perm()); err != nil {
		return err
	}
	dstRoot, err := opendir.Folder(dst)
	if err != nil {
		return err
	}
	defer dstRoot.Close()
	return copyEntries(srcRoot, dstRoot, func(name string) bool {
		return name == RunLockName || name == MixedName || name == LiveName || name == dataHeldName ||
			isMark(name) || slices.Contains(leaveOut, name)
	}, step)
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
			if copyErr = copyFile(src, dst, name, mode.Perm()); errors.Is(copyErr, regularfile.ErrNot) {
				return nil // as below; it took the file's place since the listing
			}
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
	if err != nil {
		return err
	}
	return flushTree(dst, dirs)
}

// sameFiles compares the regular files of the directory want with those in got, which
// copyTree made of it with the same skip, and wants nothing else in got. It does not
// compare where links lead, nor the rights of anything.
func sameFiles(want, got string, skip func(name string) bool) error {
	from, err := opendir.Folder(want)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := opendir.Folder(got)
	if err != nil {
		return err
	}
	defer to.Close()
	err = fs.WalkDir(to.FS(), ".", func(name string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		_, statErr := from.Lstat(name)
		if errors.Is(statErr, fs.ErrNotExist) {
			return fmt.Errorf("%s is not in the copy", name)
		}
		return statErr
	})
	if err != nil {
		return err
	}
	return fs.WalkDir(from.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		switch {
		case walkErr != nil:
			return walkErr
		case name == instance.LockFileName || skip(name):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case !d.Type().IsRegular():
			return nil
		}
		return sameFile(from, to, name)
	})
}

func sameFile(want, got *os.Root, name string) error {
	a, err := securedir.OpenForBackup(want, name)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := securedir.OpenForBackup(got, name)
	if err != nil {
		return err
	}
	defer b.Close()
	const chunk = 1 << 20
	left, right := make([]byte, chunk), make([]byte, chunk)
	for {
		n, leftErr := io.ReadFull(a, left)
		m, rightErr := io.ReadFull(b, right)
		if !bytes.Equal(left[:n], right[:m]) {
			return fmt.Errorf("%s differs from its copy", name)
		}
		if leftErr != nil || rightErr != nil {
			if errors.Is(leftErr, io.EOF) || errors.Is(leftErr, io.ErrUnexpectedEOF) {
				leftErr = nil
			}
			if errors.Is(rightErr, io.EOF) || errors.Is(rightErr, io.ErrUnexpectedEOF) {
				rightErr = nil
			}
			return errors.Join(leftErr, rightErr)
		}
	}
}

func copyFile(src, dst *os.Root, name string, perm fs.FileMode) error {
	in, err := securedir.OpenForBackup(src, name)
	if err != nil {
		return err
	}
	defer in.Close()
	if info, statErr := in.Stat(); statErr != nil || !info.Mode().IsRegular() {
		return cmp.Or(statErr, regularfile.ErrNot)
	}
	out, err := dst.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil && flushEachFile {
		err = flush.File(out)
	}
	return errors.Join(err, out.Close())
}
