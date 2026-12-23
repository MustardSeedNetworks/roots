// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// workPlace is beside the data directory on Windows. What the verb makes there
// is a securedir tree, which only administrators can open, move or replace.
func workPlace(dataDir string) (string, error) { return filepath.Dir(dataDir), nil }

// freeSpace is what this process may still write at place.
func freeSpace(place string) (free uint64, err error) {
	name, err := windows.UTF16PtrFromString(place)
	if err == nil {
		err = windows.GetDiskFreeSpaceEx(name, &free, nil, nil)
	}
	if err != nil {
		return 0, &os.PathError{Op: "GetDiskFreeSpaceEx", Path: place, Err: err}
	}
	return free, nil
}
