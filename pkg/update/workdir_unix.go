// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/MustardSeedNetworks/roots/internal/pathowner"
)

// workPlace is the directory nearest above dataDir that nobody but root and the
// verb's own account can change. Where that is the root directory, or one that
// cannot be written, it is the system's directory for such state.
func workPlace(dataDir string) (string, error) {
	near, err := ownPlace(filepath.Dir(dataDir))
	if err != nil {
		return "", err
	}
	if near != "/" && unix.Access(near, unix.W_OK) == nil {
		return near, nil
	}
	system, err := ownPlace(systemState)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(systemState); err != nil || system != resolved {
		return "", fmt.Errorf("others can change %s, and no directory above %s is safe either", systemState, dataDir)
	}
	if err = unix.Access(system, unix.W_OK); err != nil {
		return "", &os.PathError{Op: "write to", Path: system, Err: err}
	}
	return system, nil
}

func ownPlace(path string) (string, error) {
	reach, err := pathowner.Walk(path, func(uid int) bool { return uid == 0 || uid == os.Geteuid() })
	return reach.Last, err
}

// freeSpace is what this process may still write at place.
func freeSpace(place string) (uint64, error) {
	var fs unix.Statfs_t
	if err := unix.Statfs(place, &fs); err != nil {
		return 0, &os.PathError{Op: "statfs", Path: place, Err: err}
	}
	block := uint64(max(fs.Bsize, 0))
	free := fs.Bavail * block
	return free - min(free, keptBack(fs.Blocks*block)), nil
}
