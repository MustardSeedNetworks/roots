// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// waitingName says in the updater's private directory since when the repeated runs wait for
// the package manager.
const waitingName = "waiting.json"

type waiting struct {
	Boot  string    `json:"boot"`
	Since time.Time `json:"since"`
	// Said is when the log last named who holds the lock.
	Said time.Time `json:"said,omitzero"`
}

var (
	// errPackagesBusy is a package that could not go on because another program changes some.
	errPackagesBusy = errors.New("another program is changing packages")
	// errPackagesWait is errPackagesBusy before this run has stopped or changed anything.
	errPackagesWait = errors.New("an earlier update was cut short, and is finished once packages can be changed")
)

// packageLocker is a [Method] whose package manager lets one program change packages at a
// time. The locks are fcntl's.
type packageLocker interface {
	packageLocks(ctx context.Context) []string
}

func (debMethod) packageLocks(context.Context) []string {
	return []string{"/var/lib/dpkg/lock-frontend", "/var/lib/dpkg/lock"}
}

// packageLocks is where this rpm has its lock, which differs between distributions.
func (m rpmMethod) packageLocks(ctx context.Context) []string {
	out, err := m.run(ctx, "rpm", "--eval", "%{_rpmlock_path}")
	path := strings.TrimSpace(string(out))
	if err != nil || !filepath.IsAbs(path) {
		return nil
	}
	return []string{path}
}

// packagesHeld is [errPackagesBusy] with the program that holds a lock of the package
// manager, or nil. It only looks: to take the lock, even for a moment, could make
// somebody's installation fail. A lock that cannot be read counts as free.
func (u *Updater) packagesHeld(ctx context.Context) error {
	locks := u.packageLocks
	if locks == nil {
		method, ok := u.Method.(packageLocker)
		if !ok {
			return nil
		}
		locks = method.packageLocks
	}
	for _, path := range locks(ctx) {
		pid, held := lockHolder(path)
		if !held {
			continue
		}
		holder := "a program that cannot be seen from here"
		if pid > 0 {
			name, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)) // it may have ended
			holder = strings.TrimSpace(fmt.Sprintf("process %d %s", pid, name))
		}
		return fmt.Errorf("%w: %s holds %s", errPackagesBusy, holder, path)
	}
	return nil
}

// packagesWait ends a run that would finish what was cut short while busy holds the package
// manager. If the installed release and the data belong together, the service is started:
// that needs no package. A [LiveName] that cannot be read does not say what the data are.
func (u *Updater) packagesWait(ctx context.Context, busy error, together bool) error {
	err := fmt.Errorf("%w: %w", errPackagesWait, busy)
	if together && !u.mixed() && !u.liveUnread() && !u.down {
		err = errors.Join(err, u.Method.Start(ctx))
	}
	return err
}

// waitsForPackages reports that a repeated run has nothing to do but wait for the package
// manager. The first such run goes on, for the sake of a service that only has to be
// started. A lock that is held for long is named once an hour.
func (c CLI) waitsForPackages(ctx context.Context, u *Updater, boot string) bool {
	path := filepath.Join(u.runningDir(), waitingName)
	whole, err := c.build(ctx, DefaultSource)
	if err != nil {
		return false // the run says why
	}
	busy := whole.packagesHeld(ctx)
	if busy == nil {
		_ = os.Remove(path)
		return false
	}
	now := time.Now().UTC()
	var w waiting
	if readPrivate(u.runningDir(), waitingName, u.DataDirTrust, &w) != nil || w.Boot != boot {
		if private, dirErr := u.ownRunningDir(); dirErr == nil {
			_ = errors.Join(private.Close(), writePrivate(path, waiting{Boot: boot, Since: now}))
		}
		return false
	}
	said := w.Since
	if w.Said.After(said) {
		said = w.Said
	}
	if now.Sub(said) >= settleLater {
		w.Said = now
		if err = writePrivate(path, w); err == nil || onceAnHour() {
			c.Log.WarnContext(ctx, "an update that was cut short waits, because another program is changing packages",
				"event", "update.packages_busy", "since", w.Since, "error", busy)
		}
	}
	return true
}

// notCounted takes back the count of a try that the package manager did not let through.
// The next run may try at once.
func (c CLI) notCounted(ctx context.Context) {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return
	}
	boot, err := bootID()
	if err != nil {
		return
	}
	s, first := u.loadSettling(boot)
	if first || s.Tries == 0 {
		return
	}
	s.Tries, s.Last = s.Tries-1, time.Time{}
	if err = u.saveSettling(s); err != nil {
		c.Log.WarnContext(ctx, "a try that did not get through counts all the same",
			"event", "update.settling_not_recorded", "error", err)
	}
}

// waited is err, or nil if it only says that the run waits for the package manager: nobody
// has to act.
func (c CLI) waited(ctx context.Context, err error) error {
	if !errors.Is(err, errPackagesWait) {
		return err
	}
	c.Log.WarnContext(ctx, "nothing was finished now; the next run tries again", "event", "update.packages_busy", "error", err)
	return nil
}
