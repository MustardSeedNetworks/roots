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

// flushInstalled writes out what the installer put in place, and all files of changed,
// copies that a hook of the product worked on: it does not say which of them. The updater
// flushes each file that it writes itself.
//
// sync(2) begins with everything, but may return before that is done, and leaves it in the
// drive's cache. So what the product needs to start is flushed file by file as well.
func (u *Updater) flushInstalled(changed ...string) error {
	if flush.Off() {
		return nil
	}
	if err := unix.Sync(); err != nil {
		return err
	}
	if u.Product.DarwinBinary != "" {
		changed = append(changed, filepath.Dir(u.Product.DarwinBinary))
	}
	var problems []error
	for _, dir := range changed {
		problems = append(problems, flushFiles(dir))
	}
	daemon, err := os.Open(daemonFile(u.Product.LaunchdLabel))
	if err == nil {
		err = errors.Join(flush.File(daemon), daemon.Close())
	}
	if !errors.Is(err, fs.ErrNotExist) {
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}
