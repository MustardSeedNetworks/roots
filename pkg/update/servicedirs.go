// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/supportbundle"
)

// ErrServiceDir reports a directory that the Windows service would refuse to
// start on. The update or rollback was not begun, and the service was left as
// it was.
var ErrServiceDir = errors.New("the service would not start again on its data, so nothing was changed")

// ErrLinkInData reports a link in the data directory of a Windows install without a
// service. The update or rollback was not begun.
var ErrLinkInData = errors.New("there is a link in the data directory, which an update on Windows cannot undo, " +
	"so nothing was changed")

// linkAdvice follows the path of a link.
const linkAdvice = "If you did not make the link, remove it. " +
	"If you made it, put what it leads to in its place, or remove it, then try again."

const (
	serviceDirTries = 5
	serviceDirPause = 200 * time.Millisecond
)

// checkServiceDirs refuses what the service refuses when it starts, while the
// service still runs. Only a Windows service judges its directories. Without one,
// Windows still cannot go back to data with a link in it. A restore that was cut
// off is refused everywhere: the copy to go back to would hold files of two states.
func (u *Updater) checkServiceDirs(ctx context.Context) error {
	if err := supportbundle.Unfinished(u.DataDir); err != nil {
		return err
	}
	verify := u.verifyDir
	if verify == nil {
		if runtime.GOOS != "windows" {
			return nil
		}
		if !HasService(u.systemMethod()) {
			return u.checkNoLinks()
		}
		verify = verifyServiceDir
	}
	dirs := u.ServiceDirs
	if len(dirs) == 0 {
		dirs = []string{u.DataDir}
	}
	for _, dir := range dirs {
		dir, err := RealDataDir(dir)
		if err == nil {
			err = verifyLive(ctx, verify, dir)
		}
		if err != nil {
			if !refused(err) {
				return fmt.Errorf("the service's data directory could not be checked, so nothing was changed: %w", err)
			}
			err = fmt.Errorf("%w: %w", ErrServiceDir, err)
			advice := securedir.RepairAdvice(err)
			if advice == "" && errors.Is(err, securedir.ErrReparsePoint) {
				advice = linkAdvice
			}
			return addAdvice(err, advice)
		}
	}
	return nil
}

// addAdvice is err with what an administrator does about it in the lines below.
func addAdvice(err error, advice string) error {
	if advice == "" {
		return err
	}
	return fmt.Errorf("%w\n%s", err, advice)
}

// withAdvice is err, the refusal of the data directory, with its advice. The service
// refuses every link inside of a directory it verifies, whoever can change it.
func (c CLI) withAdvice(err error) error {
	for _, dir := range c.ServiceDirs {
		below, relErr := filepath.Rel(dir, c.DataDir)
		if relErr == nil && below != "." && filepath.IsLocal(below) && errors.Is(err, securedir.ErrReparsePoint) {
			return addAdvice(err, linkAdvice)
		}
	}
	return addAdvice(err, securedir.RepairAdvice(err))
}

// checkNoLinks refuses a link in the data directory, outside of what an update
// leaves in its place. The copy to go back to would hold it too, and on Windows a
// folder with a link in it is not taken for the updater's own.
func (u *Updater) checkNoLinks() error {
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	return fs.WalkDir(data.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil // it went away since the listing
		case err != nil:
			return fmt.Errorf("the data directory could not be checked, so nothing was changed: %w", err)
		case u.stays(name):
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		case entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0: // a junction is irregular
			return fmt.Errorf("%w: %s\n%s", ErrLinkInData, filepath.Join(u.DataDir, filepath.FromSlash(name)), linkAdvice)
		}
		return nil
	})
}

// verifyLive is verify for a directory the service is using: a file that goes
// away during the check, such as a database journal, fails it for no reason.
func verifyLive(ctx context.Context, verify func(string) error, dir string) error {
	for try := 1; ; try++ {
		err := verify(dir)
		if err == nil || try == serviceDirTries || refused(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(serviceDirPause):
		}
	}
}

// refused reports a verdict on what is in the directory, and not a failure to
// look at it.
func refused(err error) bool {
	return errors.Is(err, securedir.ErrUntrustedOwner) || errors.Is(err, securedir.ErrUnsafeAccess) ||
		errors.Is(err, securedir.ErrReparsePoint)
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
