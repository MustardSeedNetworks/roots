// SPDX-License-Identifier: BUSL-1.1

// Package atomicfile replaces a file so that a reader, a crash or a full disk
// sees either the old contents or the new, never a truncated mix: the data
// goes to a scratch file in the same directory, is synced, and is renamed over
// the target, and the directory is synced so the rename itself survives a
// power cut. On Windows it waits a moment for a program that has the old file open.
//
// It is for files outside a private directory (a product's config, a state
// file under an operator-chosen data directory). A file in a directory that
// pkg/securedir manages goes through securedir.WriteFile, which also checks
// the directory's ownership.
//
// A symbolic link at the target is followed on purpose: an operator who links
// a config file elsewhere keeps the link. That is wrong wherever someone less
// trusted than the writer could have planted the link, since the write then
// lands wherever the link points; such a file belongs in a securedir
// directory, whose writes refuse a link instead.
package atomicfile

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/MustardSeedNetworks/roots/internal/flush"
	"github.com/MustardSeedNetworks/roots/internal/heldfile"
	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

// WriteFile replaces path with data, created with perm. A symlinked path is
// replaced through its target, so the operator's link survives and the
// scratch file lands on the filesystem the rename has to stay within. The
// directory must already exist and be writable.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	}
	root, err := opendir.Folder(filepath.Dir(target))
	if err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	defer func() { _ = root.Close() }()
	return WriteFileIn(root, filepath.Base(target), data, perm)
}

// WriteFileIn is [WriteFile] for a name relative to root, so every step —
// scratch file, rename, directory sync — stays inside it even if a path
// component is swapped for a link mid-write. name's directory must exist.
func WriteFileIn(root *os.Root, name string, data []byte, perm os.FileMode) error {
	dir, base := filepath.Split(filepath.Clean(name))
	return ReplaceIn(root, name, filepath.Join(dir, "."+base+".tmp-"+rand.Text()), data, perm, nil)
}

// ReplaceIn is [WriteFileIn] with the name of the scratch file, which has to be in the
// same directory. One left there by a write that was cut short is removed first and never
// written through. ready, if there is one, is called when the scratch file has its content,
// and may still change its owner: nobody finds the file under name before that.
func ReplaceIn(root *os.Root, name, scratch string, data []byte, perm os.FileMode, ready func() error) error {
	dir, base := filepath.Split(filepath.Clean(name))
	if base == "" || base == "." || base == ".." {
		return fmt.Errorf("atomicfile: %q does not name a file", name)
	}
	if err := root.Remove(scratch); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("atomicfile: remove what an earlier write left: %w", err)
	}
	f, err := root.OpenFile(scratch, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("atomicfile: create scratch file: %w", err)
	}
	if err = fill(f, data, perm); err == nil && ready != nil {
		err = ready()
	}
	if err == nil {
		// Without it the rename can be durable while the bytes, or the owner, are not.
		err = flush.File(f)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("atomicfile: write %s: %w", name, err), f.Close(), root.Remove(scratch))
	}
	if err = Rename(root, scratch, filepath.Join(dir, base)); err != nil {
		return errors.Join(fmt.Errorf("atomicfile: replace %s: %w", name, err), f.Close(), root.Remove(scratch))
	}
	// Windows cannot flush a directory, and NTFS keeps a file's name with the file.
	if runtime.GOOS == "windows" {
		err = flush.File(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("atomicfile: write out the name %s: %w", name, err)
	}
	return SyncDir(root, dir)
}

// Rename is root's Rename for a target that may be in use. Windows refuses to replace a
// file that something else has open, so this tries again for about two seconds.
func Rename(root *os.Root, from, to string) error {
	return heldfile.Wait(heldfile.Moment, func() error { return root.Rename(from, to) })
}

func fill(f *os.File, data []byte, perm os.FileMode) error {
	if _, err := f.Write(data); err != nil {
		return err
	}
	// The umask narrowed perm at create; the caller asked for perm.
	return f.Chmod(perm)
}

// SyncDir makes a rename in dir, a directory under root, durable. Windows cannot
// flush a directory that [os.Root] has opened; NTFS journals the rename's metadata
// itself. A file system that cannot flush a directory at all has nothing more to
// offer, so that is no failure.
func SyncDir(root *os.Root, dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if dir == "" {
		dir = "."
	}
	d, err := root.Open(dir)
	if err != nil {
		return fmt.Errorf("atomicfile: open directory: %w", err)
	}
	err = flush.File(d)
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) {
		err = nil
	}
	if closeErr := d.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("atomicfile: sync directory: %w", err)
	}
	return nil
}
