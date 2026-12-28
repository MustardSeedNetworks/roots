// SPDX-License-Identifier: BUSL-1.1

package instance

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

// Published returns what is written in the lock file in dir, whether or not a
// holder is alive. Only a caller that knows the holder's process some other way,
// such as from the service manager, can rely on it: compare [Info.PID].
//
// Unlike [Probe] it never takes the lock, not even for a moment, so it can be
// asked again and again while a holder starts, also one of a release whose [Acquire]
// tries only once.
func Published(dir string) (Info, error) {
	root, err := opendir.Folder(dir)
	if err != nil {
		return Info{}, fmt.Errorf("open data directory %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	file, err := openLockFile(root, os.O_RDONLY)
	if err != nil {
		return Info{}, fmt.Errorf("open instance lock %s: %w", filepath.Join(dir, LockFileName), err)
	}
	defer func() { _ = file.Close() }()
	return readRecord(file), nil
}
