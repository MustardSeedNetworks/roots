// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/MustardSeedNetworks/roots/internal/flush"
)

// flushInstalled writes out the volumes that hold the data directory, what was changed
// beside it and in place, a copy that a hook of the product changed included, and what the
// installer put in place.
func flushInstalled(dataDir, place string, _ ...string) error {
	var problems []error
	done := map[int32]bool{}
	for _, path := range []string{dataDir, place, "/Applications", "/Library", "/usr/local"} {
		if err := syncVolume(path, done); err != nil && !errors.Is(err, fs.ErrNotExist) {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

// What fsync_volume_np(3) is made of. A plain sync(2) returns before all is written and
// leaves it in the drive's cache.
const (
	syncVolumeRequest = 0x80044101 // _IOW('A', 1, uint32_t), FSIOC_SYNC_VOLUME
	syncVolumeFull    = 1
	syncVolumeWait    = 2
)

// syncVolume writes out the volume that holds path, unless it is in done.
func syncVolume(path string, done map[int32]bool) error {
	if flush.Off() {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	var on unix.Stat_t
	if err = unix.Fstat(int(dir.Fd()), &on); err != nil {
		return &os.PathError{Op: "fstat", Path: path, Err: err}
	}
	if done[on.Dev] {
		return nil
	}
	flags := uint32(syncVolumeFull | syncVolumeWait)
	_, _, errno := unix.Syscall6(unix.SYS_FFSCTL, dir.Fd(), syncVolumeRequest, uintptr(unsafe.Pointer(&flags)), 0, 0, 0)
	if errno != 0 {
		return &os.PathError{Op: "sync the volume of", Path: path, Err: errno}
	}
	done[on.Dev] = true
	return nil
}
