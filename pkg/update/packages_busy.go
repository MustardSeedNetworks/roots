// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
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
	// errNotBegun is errPackagesBusy before a new update has stopped or changed anything.
	errNotBegun = errors.New("the update was not begun, and nothing was changed")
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

// locksPackages is what names the locks, or nil: nothing says that packages change.
func (u *Updater) locksPackages() func(ctx context.Context) []string {
	if u.packageLocks != nil {
		return u.packageLocks
	}
	if method, ok := u.systemMethod().(packageLocker); ok {
		return method.packageLocks
	}
	return nil
}

// packagesHeld is [errPackagesBusy] with the program that holds a lock of the package
// manager, or nil. It only looks: to take the lock, even for a moment, could make
// somebody's installation fail. A lock that cannot be read counts as free. On Windows it is
// [installerAtWork], so the updater must have no package command of its own under way.
func (u *Updater) packagesHeld(ctx context.Context) error {
	return cmp.Or(installerAtWork(), u.packagesLocked(ctx))
}

// packagesLocked is the part of packagesHeld that also holds after a package command of the
// updater's own.
func (u *Updater) packagesLocked(ctx context.Context) error {
	locks := u.locksPackages()
	if locks == nil {
		return nil
	}
	for _, path := range locks(ctx) {
		pid, held := lockHolder(path)
		if !held {
			continue
		}
		holder, values := "a program that cannot be seen from here", apierr.Values{"lock": path}
		if pid > 0 {
			name, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)) // it may have ended
			holder = strings.TrimSpace(fmt.Sprintf("process %d %s", pid, name))
			values["process"], values["program"] = pid, strings.TrimSpace(string(name))
		}
		return says(fmt.Errorf("%w: %s holds %s", errPackagesBusy, holder, path), textPackagesBusy, values)
	}
	return nil
}

// mayBegin is [errNotBegun] while another program changes packages. The update would stop
// the service only to wait for that program or to fail.
func (u *Updater) mayBegin(ctx context.Context) error {
	if busy := u.packagesHeld(ctx); busy != nil {
		return fmt.Errorf("%w: %w", errNotBegun, busy)
	}
	return nil
}

// installWaits is mayBegin for an install that was asked for. A waiting request is not taken
// then.
func (u *Updater) installWaits(ctx context.Context) error {
	req, found, err := PendingRequest(u.DataDir)
	if u.request != nil {
		req, found, err = *u.request, true, nil
	}
	if err == nil && found && req.Action == ActionInstall {
		return u.mayBegin(ctx)
	}
	return nil // whoever takes it says what is wrong with it
}

// takeRequest is [TakeRequest], but leaves a request to install where it is until
// [Updater.dropAnswered]: an update that then has to wait for the package manager was not
// begun. Nobody writes the file again for that, which would start the updater again at once.
func (u *Updater) takeRequest(unfinished bool) (Request, bool, error) {
	req, found, err := PendingRequest(u.DataDir)
	if unfinished || err != nil || !found || req.Action != ActionInstall {
		return TakeRequest(u.DataDir)
	}
	u.answers = &req
	return req, true, nil
}

// dropAnswered removes the request that this run answers. Another one that has replaced it
// stays. The end of the run does so once more, for a service that was just raising it.
func (u *Updater) dropAnswered() error {
	if u.answers == nil {
		return nil
	}
	return dropRequest(u.DataDir, *u.answers)
}

// keepRequest puts back what dropAnswered has removed, for an update that was not begun
// after all. A newer request stays. None comes between the look and the write: the service is
// normally still stopped, and a scheduled run, which can keep an automatic install as a
// request, ends before that while this one has the updater's own lock. Writing it starts
// nothing on Windows.
func (u *Updater) keepRequest() error {
	if u.answers == nil {
		return nil
	}
	if _, found, err := PendingRequest(u.DataDir); err != nil || found {
		return err
	}
	return SaveRequest(u.DataDir, *u.answers)
}

// hasWaited is a request to install that has waited for the package manager and need not any
// more. It may have waited for a run too, for example of an update by hand, after which no
// service raises it. On macOS, where nothing says that packages change, there is never one, so
// its uninstaller, which runs this, starts nothing.
func (c CLI) hasWaited(ctx context.Context) (req Request, over bool) {
	st, found, err := LoadStatus(c.DataDir)
	if err != nil || !found || st.Outcome != OutcomePackagesBusy && st.Outcome != OutcomeRunActive {
		return Request{}, false
	}
	req, found, err = PendingRequest(c.DataDir)
	if err != nil || !found || req.Action != ActionInstall {
		return Request{}, false
	}
	if active, lockErr := runLockHeld(c.DataDir); lockErr != nil || active {
		return Request{}, false
	}
	u, err := c.build(ctx, DefaultSource)
	return req, err == nil && (u.locksPackages() != nil || askInstaller != nil) && u.packagesHeld(ctx) == nil
}

// packagesPatience is how long a request to install waits for the package manager. A data
// directory can outlast its product, and a later installation must not carry out what
// somebody asked for long ago.
const packagesPatience = 24 * time.Hour

// errPackagesTooLong is why such a request is dropped.
var errPackagesTooLong = errors.New("the update was not installed, because other programs kept changing packages; ask again")

// overdue is an administrator's request that has waited longer than that, or, for a scheduled
// run, one from the future: the clock was set since. The other runs start with the computer,
// whose clock can be wrong until it is set. An automatic request may wait: whether it is still
// wanted is looked at when it is taken. Only a request that waited for packages last is meant:
// one that waits for a run is the service's to raise.
func (c CLI) overdue(scheduled bool) (Request, bool) {
	st, found, err := LoadStatus(c.DataDir)
	if err != nil || !found || st.Outcome != OutcomePackagesBusy {
		return Request{}, false
	}
	req, found, err := PendingRequest(c.DataDir)
	age := time.Since(req.firstAsked())
	return req, err == nil && found && req.Action == ActionInstall && req.Trigger == TriggerRequest &&
		(age >= packagesPatience || scheduled && age < -time.Minute)
}

// dropOverdue drops such a request and records why. An updater that is running answers it
// itself.
func (c CLI) dropOverdue(ctx context.Context, scheduled bool) error {
	if _, over := c.overdue(scheduled); !over {
		return nil
	}
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return err
	}
	u.Log = c.Log
	ended, err := u.holdRunning()
	if errors.Is(err, ErrUpdateRunning) {
		return nil
	}
	if err != nil {
		// Like in [Updater.Run], that must not stop the rest of the run.
		c.Log.WarnContext(ctx, "whether an update is running is not known, so a request that has waited too long stays",
			"event", "update.running_unmarked", "error", err)
		return nil
	}
	defer ended()
	req, over := c.overdue(scheduled)
	if !over {
		return nil
	}
	if taken, err := takeSame(c.DataDir, req); !taken {
		return err
	}
	c.Log.WarnContext(ctx, errPackagesTooLong.Error(), "event", "update.request_overdue", "asked", req.firstAsked())
	return SaveStatus(c.DataDir, StatusFor(time.Now(), c.Running, "", errPackagesTooLong))
}

// raiseWaiting writes a request that has waited again, which starts the updater as the
// request did. A repeated run does not install it, as it uses no network. Only these runs
// write it, minutes apart, so they do not come near the limit at which systemd stops
// watching for requests. On Windows nothing watches the file, and the updater's own task is
// started. The next run tries again if that fails.
func (c CLI) raiseWaiting(ctx context.Context) error {
	req, over := c.hasWaited(ctx)
	if !over {
		return nil
	}
	_, raised, err := raise(c.DataDir, req)
	if err != nil || !raised {
		return err
	}
	start := c.startUpdater
	if start == nil {
		start = NewStarter(c.Product, c.Log).Start
	}
	if err = start(ctx); err != nil && onceAnHour() {
		c.Log.WarnContext(ctx, "the updater could not be started for a request that has waited",
			"event", "update.starter_failed", "error", err)
	}
	return nil
}

// packagesWait ends a run that would finish what was cut short while busy holds the package
// manager. If the installed release is the one that ran before, as own says, on its own
// data, the service is started: that needs no package. The other one is not: its package may
// be half installed, and nobody would undo the update if it does not work. A [LiveName] that
// cannot be read does not say what the data are.
//
// later says that somebody has installed the release since. What it saves stays in use. If the
// service runs otherwise, what it saves can be replaced when this goes on.
func (u *Updater) packagesWait(ctx context.Context, busy error, own, later bool) error {
	const stays = "If the service is stopped, it stays so until then, because "
	stopped, startErr, kept, replacing := "", error(nil), "", false
	if !later && !u.mixed() {
		kept = ". What is saved until then may end up only in " + u.replacedDir()
	}
	switch {
	case u.down:
	case errors.Is(busy, errInstallerAtWork):
		stopped, replacing = stays+"that can be replacing the program. ", true
	case u.mixed() || u.liveUnread():
		stopped = stays + "its data are not known to be of one release. "
	case !own:
		stopped = stays + "the installed release, " + strings.TrimPrefix(u.Running, "v") + ", is not known to work with its data. "
	case u.programReplaced():
		stopped, replacing = stays+programChanged+". ", true
		u.sayReplaced(ctx)
	default:
		if startErr = u.Method.Start(ctx); startErr != nil {
			stopped = "The service is down, because it could not be started. "
		}
	}
	wait := says(fmt.Errorf("%w: %w. %s%s%s", errPackagesWait, busy, stopped, goesOnByItself, kept),
		textGoesOn, apierr.Values{"minutes": int(settleEvery.Minutes())})
	switch {
	case startErr != nil:
		startErr = says(fmt.Errorf("start the service: %w", startErr), textNotStarted, nil)
	case replacing:
		wait = says(wait, textBeingReplaced, nil)
	case stopped != "":
		wait = says(wait, textStaysStopped, nil)
	}
	if kept != "" {
		wait = says(wait, textSavedApart, apierr.Values{"folder": u.replacedDir()})
	}
	return errors.Join(wait, startErr)
}

var goesOnByItself = fmt.Sprintf("It goes on by itself, within %d minutes of the other program's end", int(settleEvery.Minutes()))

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

func (u *Updater) sayReplaced(ctx context.Context) {
	u.log().WarnContext(ctx, "the service was not started, because "+programChanged,
		"event", "update.program_replaced", "running", u.Running)
}

// startUnrepaired starts the release that this run has seen healthy and has stopped for its
// package, which could not go on because of err.
func (u *Updater) startUnrepaired(ctx context.Context, err error) error {
	if errors.Is(err, errPackagesBusy) && u.programReplaced() {
		u.sayReplaced(ctx)
		return errors.Join(err, says(
			errors.New("the service stays stopped until that program has ended, because "+programChanged), textBeingReplaced, nil))
	}
	if startErr := u.Method.Start(ctx); startErr != nil {
		return errors.Join(err, says(
			fmt.Errorf("the service is down, because it could not be started: %w", startErr), textNotStarted, nil))
	}
	return err
}

// sayWaiting puts why an unfinished update waits in the status, for whoever asks why the
// service is down or the update takes so long. It is the only text that the status of an unfinished one has, and is empty
// once a run goes on with it. The caller holds the updater's own lock: this writes the whole
// status again. said is whether that is new.
func sayWaiting(ctx context.Context, log *slog.Logger, dataDir string, waits error) (said bool) {
	why := ""
	if waits != nil {
		why = waits.Error()
	}
	st, found, err := LoadStatus(dataDir)
	if err != nil || !found || st.Outcome != OutcomeUnsettled || st.Error == why {
		return false
	}
	st.Error = why
	st = st.withCodes(waits)
	if err = SaveStatus(dataDir, st); err != nil {
		log.WarnContext(ctx, "could not record why the update waits", "event", "update.status_failed", "error", err)
	}
	return err == nil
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
