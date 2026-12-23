// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
)

// RunLockName is the advisory lock file in the daemon's data directory. The
// daemon holds it while any measurement or simulation it must not interrupt
// is active (the product decides what counts); the update verb holds it from
// before it resolves a release until the new version is healthy. A run
// therefore never starts against a binary that is being replaced, and an
// update never starts under a run: the products are measurement instruments,
// and a run that straddles two builds measured neither.
//
// The service's account owns the file and can hold the lock for as long as it
// likes, which keeps updates and [HoldData] away. Stopping the service ends that.
const RunLockName = "run.lock"

// ErrRunLockHeld reports that another process holds the run lock.
var ErrRunLockHeld = errors.New("the run lock is held by another process")

// RunGuard holds the run lock while at least one holder in this process
// needs it. The daemon needs the count: a cancelled run plan keeps its hold
// until its executor has actually stopped, which can be after the next run
// has started.
type RunGuard struct {
	dir string

	mu      sync.Mutex
	file    *os.File
	holders int
}

// NewRunGuard returns a guard for the run lock in dir. It touches nothing
// until the first Acquire.
func NewRunGuard(dir string) *RunGuard {
	return &RunGuard{dir: dir}
}

// Acquire adds a holder, taking the lock if this is the first. It never
// waits: it returns ErrRunLockHeld when another process holds the lock. The
// returned release may be called more than once; only the first call counts.
func (g *RunGuard) Acquire() (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.holders == 0 {
		file, openErr := openRunLock(g.dir)
		if openErr != nil {
			return nil, fmt.Errorf("open run lock: %w", openErr)
		}
		locked, lockErr := tryLock(file)
		if lockErr != nil {
			_ = file.Close()
			return nil, fmt.Errorf("lock %s: %w", file.Name(), lockErr)
		}
		if !locked {
			_ = file.Close()
			return nil, ErrRunLockHeld
		}
		g.file = file
	}
	g.holders++
	return sync.OnceFunc(g.release), nil
}

func (g *RunGuard) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.holders--
	if g.holders > 0 {
		return
	}
	_ = unlock(g.file)
	_ = g.file.Close()
	g.file = nil
}

// openRunLock opens the run lock in dir, creating it if needed. Whichever
// side creates it, the daemon or the verb running as root, the file is given
// the data directory's owner, so the daemon can always open it. Only a file
// this call just created is chowned: one already there could be a hard link
// the service account planted.
func openRunLock(dir string) (*os.File, error) {
	root, err := OpenDataDir(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.OpenFile(RunLockName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return openExistingRunLock(root)
	}
	if err != nil {
		return nil, err
	}
	if Privileged() {
		if err = shareInDataDir(root, RunLockName); err != nil {
			return nil, errors.Join(err, file.Close())
		}
	}
	return file, nil
}

// errNotRunLock is something else in the run lock's place.
var errNotRunLock = errors.New("it is a link or not a regular file; remove it and try again")

// openExistingRunLock judges the file it opened: the service account could have
// put something else in its place. A second name is no reason to refuse, since
// a restore that was cut short leaves one, and nothing is ever written to it.
func openExistingRunLock(root *os.Root) (*os.File, error) {
	listed, err := root.Lstat(RunLockName)
	if err != nil {
		return nil, err
	}
	if !listed.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", RunLockName, errNotRunLock)
	}
	file, err := root.OpenFile(RunLockName, os.O_RDWR|openNoWait, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err == nil && !os.SameFile(listed, opened) {
		err = fmt.Errorf("%s: %w", RunLockName, errNotRunLock)
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}
