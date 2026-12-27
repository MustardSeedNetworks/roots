// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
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
// manager. If the installed release is the one that ran before, as own says, on its own
// data, the service is started: that needs no package. The other one is not: its package may
// be half installed, and nobody would undo the update if it does not work. A [LiveName] that
// cannot be read does not say what the data are.
func (u *Updater) packagesWait(ctx context.Context, busy error, own bool) error {
	const stays = "If the service is stopped, it stays so until then, because "
	stopped, startErr := "", error(nil)
	switch {
	case u.down:
	case u.mixed() || u.liveUnread():
		stopped = stays + "its data are not known to be of one release. "
	case !own:
		stopped = stays + "the installed release, " + strings.TrimPrefix(u.Running, "v") + ", is not known to work with its data. "
	case u.programReplaced():
		stopped = stays + programChanged + ". "
	default:
		if startErr = u.Method.Start(ctx); startErr != nil {
			stopped = "The service is down, because it could not be started. "
		}
	}
	return errors.Join(fmt.Errorf("%w: %w. %sIt goes on by itself, within %d minutes of the other program's end",
		errPackagesWait, busy, stopped, int(settleEvery.Minutes())), startErr)
}

const programChanged = "the installed program was replaced meanwhile"

// programReplaced reports that the installed program is no longer the one this run is made of,
// which is the release it has looked at. Whoever holds the package manager's lock may be
// replacing just that package. Only Linux has such a lock.
func (u *Updater) programReplaced() bool {
	own, installed := u.ownProgram, u.installedProgram
	if own == "" {
		if runtime.GOOS != "linux" {
			return false
		}
		own = "/proc/self/exe" // the file itself, not what has its name now
		// The kernel adds " (deleted)" to the name of a file that was replaced, and
		// [os.Executable] takes that off, so this is the file that has the name now.
		var err error
		if installed, err = os.Executable(); err != nil {
			return true
		}
	}
	mine, err := os.Stat(own)
	now, nowErr := os.Stat(installed)
	return err != nil || nowErr != nil || !os.SameFile(mine, now)
}

// startUnrepaired starts the release that this run has seen healthy and has stopped for its
// package, which could not go on because of err.
func (u *Updater) startUnrepaired(ctx context.Context, err error) error {
	if errors.Is(err, errPackagesBusy) && u.programReplaced() {
		return errors.Join(err, errors.New("the service stays stopped until that program has ended, because "+programChanged))
	}
	if startErr := u.Method.Start(ctx); startErr != nil {
		return errors.Join(err, fmt.Errorf("the service is down, because it could not be started: %w", startErr))
	}
	return err
}

// sayWaiting puts why an unfinished update waits in the status, for whoever asks why the
// service is down or the update takes so long. It is the only text that the status of an unfinished one has, and is empty
// once a run goes on with it. The caller holds the updater's own lock: this writes the whole
// status again.
func sayWaiting(ctx context.Context, log *slog.Logger, dataDir, why string) {
	st, found, err := LoadStatus(dataDir)
	if err != nil || !found || st.Outcome != OutcomeUnsettled || st.Error == why {
		return
	}
	st.Error = why
	if err = SaveStatus(dataDir, st); err != nil {
		log.WarnContext(ctx, "could not record why the update waits", "event", "update.status_failed", "error", err)
	}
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
			c.Log.WarnContext(ctx, "an update that was cut short waits, because another program is changing packages; "+
				"the status says whether the service is stopped until then",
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
