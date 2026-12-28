// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// Windows Installer has no lock that somebody else could look at, and only its own calls
// wait for each other: the updater's comes after it has stopped the service. So it counts
// as another program that changes packages for as long as it is at work, for any program.

var (
	// askInstaller is whether Windows Installer is at work. It is nil on other systems.
	askInstaller func() (bool, error)
	// leftUpgrade is whether an upgrade by hand of the service was cut off by a restart of
	// the computer, and its last step is still owed. It is nil on other systems too.
	leftUpgrade func(service string) bool

	errInstallerAtWork = fmt.Errorf("%w: Windows Installer is at work", errPackagesBusy)
)

// afterBoot is how long the repeated runs leave a computer that has just started alone. The
// packages have the first one come then. After a shutdown with fast startup they do not
// wait: the services go on in the state they were in.
const afterBoot = 2 * time.Minute

// installerAtWork is [errInstallerAtWork] or nil. If Windows cannot say, nobody is. The
// caller has no package command of its own under way.
func installerAtWork() error {
	if askInstaller == nil {
		return nil
	}
	if runs, _ := askInstaller(); !runs { // [CLI.askInstaller] logs why
		return nil
	}
	return errInstallerAtWork
}

// askInstaller is [installerAtWork] for the steps of a run before a new update begins. It
// logs if Windows cannot say, for the repeated runs once an hour.
func (c CLI) askInstaller(ctx context.Context, args Args) error {
	if askInstaller == nil {
		return nil
	}
	runs, err := askInstaller()
	if err != nil && (!args.Settle || onceAnHour()) {
		c.Log.WarnContext(ctx, "whether Windows Installer is at work is not known", "event", "update.installer_unknown", "error", err)
	}
	if !runs {
		return nil
	}
	return errInstallerAtWork
}

// waitsForInstaller ends a run that has to leave everything as it is, because busy may be
// replacing just this program: one that only looks for what was cut off, and any with
// something to finish. A new update goes on, and finds busy itself before it changes
// anything.
func (c CLI) waitsForInstaller(ctx context.Context, args Args, aside bool, busy error) (over bool, err error) {
	if busy == nil {
		return false, nil
	}
	if !c.unfinished() && !c.downWithoutRecord(ctx) && !aside {
		return args.Settle, nil
	}
	why := says(says(fmt.Errorf("%w: %w. If the service is stopped, it stays so until then. %s", errPackagesWait, busy, goesOnByItself),
		textGoesOn, apierr.Values{"minutes": int(settleEvery.Minutes())}), textBeingReplaced, nil)
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return true, err
	}
	ended, err := u.holdRunning()
	switch {
	case err == nil:
		defer ended()
		if sayWaiting(ctx, c.Log, c.DataDir, why) {
			c.Log.WarnContext(ctx, "nothing was finished now; the next run tries again", "event", "update.packages_busy", "error", why)
		}
	case errors.Is(err, ErrUpdateRunning):
		why = err // the installer is that update's
	default:
		c.Log.WarnContext(ctx, "could not record why the update waits", "event", "update.status_failed", "error", err)
	}
	if args.Settle || args.Scheduled {
		return true, nil
	}
	return true, why
}
