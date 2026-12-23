// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// ErrServiceDir reports a directory that the Windows service would refuse to
// start on. The update or rollback was not begun, and the service was left as
// it was.
var ErrServiceDir = errors.New("the service would not start again on its data, so nothing was changed")

const (
	serviceDirTries = 5
	serviceDirPause = 200 * time.Millisecond
)

// checkServiceDirs refuses what the service refuses when it starts, while the
// service still runs. Only a Windows service judges its directories.
func (u *Updater) checkServiceDirs(ctx context.Context) error {
	verify := u.verifyDir
	if verify == nil {
		if runtime.GOOS != "windows" || !HasService(u.Method) {
			return nil
		}
		verify = verifyServiceDir
	}
	dirs := u.ServiceDirs
	if len(dirs) == 0 {
		dirs = []string{u.DataDir}
	}
	for _, dir := range dirs {
		if err := verifyLive(ctx, verify, dir); err != nil {
			err = fmt.Errorf("%w: %w", ErrServiceDir, err)
			if step, ok := securedir.RepairStep(err); ok {
				err = fmt.Errorf("%w\nIf %s belongs there, repair it in PowerShell as administrator and try again: %s",
					err, step.File, step.Command)
			}
			return err
		}
	}
	return nil
}

// verifyLive is verify for a directory the service is using: a file that goes
// away during the check, such as a database journal, fails it for no reason.
func verifyLive(ctx context.Context, verify func(string) error, dir string) error {
	for try := 1; ; try++ {
		err := verify(dir)
		if err == nil || try == serviceDirTries || errors.Is(err, securedir.ErrUntrustedOwner) ||
			errors.Is(err, securedir.ErrUnsafeAccess) || errors.Is(err, securedir.ErrReparsePoint) {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(serviceDirPause):
		}
	}
}

// verifyServiceDir judges dir as a service does, which runs as LocalSystem: it
// trusts no account beside the system's own. The account running the update is
// not one of them, though its own files would look right to it.
func verifyServiceDir(dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil // the service makes it
	}
	canonical, err := securedir.Canonical(dir, securedir.Options{})
	if err != nil {
		return err
	}
	return securedir.Verify(canonical, securedir.Options{})
}
