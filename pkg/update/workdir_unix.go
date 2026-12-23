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

// roomApart is the free space at place, and whether that is another file system
// than dataDir's.
func roomApart(place, dataDir string) (free uint64, separate bool, err error) {
	var a, b unix.Stat_t
	if err = unix.Stat(place, &a); err != nil {
		return 0, false, &os.PathError{Op: "stat", Path: place, Err: err}
	}
	if err = unix.Stat(dataDir, &b); err != nil {
		return 0, false, &os.PathError{Op: "stat", Path: dataDir, Err: err}
	}
	var fs unix.Statfs_t
	if err = unix.Statfs(place, &fs); err != nil {
		return 0, false, &os.PathError{Op: "statfs", Path: place, Err: err}
	}
	return fs.Bavail * uint64(max(fs.Bsize, 0)), a.Dev != b.Dev, nil
}
