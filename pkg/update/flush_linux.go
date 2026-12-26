// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/MustardSeedNetworks/roots/internal/flush"
)

// flushEachFile is off because flushTree writes the whole file system out at
// once: one call, where a file at a time takes a slow disk seconds with the
// service stopped.
const flushEachFile = false

// flushTree writes out what was copied into dst.
func flushTree(dst *os.Root, _ []string) error { return syncFS(dst.Name()) }

// flushInstalled writes out what the package manager installed, the data
// directory, which may be a file system of its own, and what was changed beside
// it and in place, a copy that a hook of the product changed included. dpkg flushes its files itself and rpm does not, and an
// update must not be called finished while its program could still turn out
// empty after a power cut. It names the file systems, because a plain sync also
// waits for every other one on the host, a network mount that is down included.
func flushInstalled(dataDir, place string, _ ...string) error {
	var problems []error
	for _, path := range []string{dataDir, filepath.Dir(dataDir), place, "/var/lib", "/usr", "/etc"} {
		if err := syncFS(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

// syncFS writes out the file system that holds path.
func syncFS(path string) error {
	if flush.Off() {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = unix.Syncfs(int(dir.Fd())); err != nil {
		return &os.PathError{Op: "syncfs", Path: path, Err: err}
	}
	return nil
}
