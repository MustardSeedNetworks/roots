// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// The run lock does not say who holds it: the service does while it measures,
// and its account can at any time. So the verb also holds a lock of its own, in
// a private directory in its place, from the start of a run to the end. The
// system lets go of it when the verb dies, so what is left behind by one that
// did does not look like one that runs. Windows may take a moment to do so.

const runningLockName = "lock"

// runningPatience is how long the verb waits for somebody who only asks whether
// one is running, which takes the lock for a moment.
const runningPatience = time.Second

func (u *Updater) runningDir() string { return filepath.Join(u.place, "."+u.Product.Name+"-updating") }

// holdRunning says that this run is under way until release is called. It is
// [ErrUpdateRunning] while another one is.
func (u *Updater) holdRunning() (release func(), err error) {
	private, err := u.ownRunningDir()
	if err != nil {
		return nil, err
	}
	defer private.Close()
	file, err := private.OpenFile(runningLockName, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for until := time.Now().Add(runningPatience); ; time.Sleep(runningPatience / 20) {
		locked, lockErr := tryLock(file)
		if locked {
			return func() { _ = errors.Join(unlock(file), file.Close()) }, nil
		}
		if lockErr != nil || time.Now().After(until) {
			if lockErr == nil {
				lockErr = ErrUpdateRunning
			}
			return nil, errors.Join(lockErr, file.Close())
		}
	}
}

// ownRunningDir opens the directory, and makes it if need be. On Windows the
// place can be one where any user may create entries, so what is there under the
// name and is not the verb's own is removed first. No link is followed.
func (u *Updater) ownRunningDir() (*os.Root, error) {
	dir := u.runningDir()
	private, err := openPrivateDir(dir, u.DataDirTrust)
	if err == nil {
		return private, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		u.log().Warn("removing what somebody else put in the place of the update's own directory",
			"event", "update.running_replaced", "path", dir, "error", err)
		if err = os.RemoveAll(dir); err != nil {
			return nil, err
		}
	}
	if err = makePrivateDir(dir, u.DataDirTrust); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	return openPrivateDir(dir, u.DataDirTrust)
}

// updateRunning reports a run that is under way in another process. It writes
// nothing. An error means that something is there and cannot be judged.
func (u *Updater) updateRunning() (bool, error) {
	private, err := openPrivateDir(u.runningDir(), u.DataDirTrust)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer private.Close()
	file, err := private.OpenFile(runningLockName, os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	locked, err := tryLock(file)
	if locked {
		err = unlock(file)
	}
	return err == nil && !locked, err
}
