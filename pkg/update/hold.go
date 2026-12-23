// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

var (
	// ErrUnfinished refuses a change to data that finishing an update may replace.
	ErrUnfinished = errors.New("an update was cut off before it was finished")
	// ErrDataInUse refuses a command while an update runs, or while the service or
	// another command must not be interrupted.
	ErrDataInUse = errors.New("the data is in use by an update, a running test or another command: " +
		"wait for it to end, then run this command again")
)

// CheckFinished refuses, with [ErrUnfinished], a command that changes the data
// while an update or a rollback has to be finished: that may put another copy in
// place, and the change would be gone. While one is running it is
// [ErrDataInUse]. It writes nothing, and it needs the rights the updater has:
// a command run as root calls it before it gives root up (pkg/runas), and
// [HoldData] after.
func CheckFinished(p Product, dataDir string, trust securedir.Options) error {
	if u, err := lookAt(p, dataDir, "", trust); err == nil {
		switch running, err := u.updateRunning(); {
		case running:
			return ErrDataInUse
		case err != nil && (Privileged() || !errors.Is(err, fs.ErrPermission)):
			// Only the service's own account cannot look. HoldData still finds the
			// run lock held.
			return fmt.Errorf("see whether an update is running: %w", err)
		}
	}
	if !Unfinished(p, dataDir, trust) {
		return nil
	}
	return fmt.Errorf("%w: %s to finish it, then run this command again", ErrUnfinished, p.runUpdate())
}

// HoldData keeps updates away from dataDir while a command an administrator runs
// reads or replaces what is in it, until release is called. It refuses, with
// [ErrDataInUse], while one is running, and with [ErrStateMixed] when one was cut
// off while it replaced the data. It comes before the instance lock.
//
// It is the run lock, and may create that file, so a command calls it as the
// account that owns the data. That account can also hold it for as long as it
// likes, which keeps updates and commands away: stopping the service ends that.
//
// An update runs the commands of the product's own package scripts while it holds
// this lock. Those must not call it.
func HoldData(p Product, dataDir string) (release func(), err error) {
	if _, err = os.Lstat(dataDir); errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil // nothing an update could replace
	}
	release, err = NewRunGuard(dataDir).Acquire()
	if errors.Is(err, ErrRunLockHeld) {
		return nil, ErrDataInUse
	}
	if err != nil {
		return nil, err
	}
	if err = CheckState(p, dataDir); err != nil {
		release()
		return nil, err
	}
	return release, nil
}
