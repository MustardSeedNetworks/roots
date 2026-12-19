// SPDX-License-Identifier: BUSL-1.1

// Package atomicfile replaces a file so that a reader, a crash or a full disk
// sees either the old contents or the new, never a truncated mix: the data
// goes to a scratch file in the same directory, is synced, and is renamed over
// the target, and the directory is synced so the rename itself survives a
// power cut.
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
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
	root, err := os.OpenRoot(filepath.Dir(target))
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
	if base == "" || base == "." || base == ".." {
		return fmt.Errorf("atomicfile: %q does not name a file", name)
	}
	tmp := filepath.Join(dir, "."+base+".tmp-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("atomicfile: create scratch file: %w", err)
	}
	// A no-op once the rename has succeeded: tmp no longer names a file.
	defer func() { _ = root.Remove(tmp) }()

	_, err = f.Write(data)
	if err == nil {
		// The umask narrowed perm at create; the caller asked for perm.
		err = f.Chmod(perm)
	}
	if err == nil {
		// Without it the rename can be durable while the bytes are not.
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("atomicfile: write %s: %w", name, err)
	}
	if err := root.Rename(tmp, filepath.Join(dir, base)); err != nil {
		return fmt.Errorf("atomicfile: replace %s: %w", name, err)
	}
	return syncDir(root, dir)
}

// syncDir makes the rename durable. Windows cannot open a directory for
// flushing; NTFS journals the rename's metadata itself.
func syncDir(root *os.Root, dir string) error {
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
	err = d.Sync()
	if closeErr := d.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("atomicfile: sync directory: %w", err)
	}
	return nil
}
