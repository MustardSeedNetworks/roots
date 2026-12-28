// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// An update can lose power after it stopped the service. What is then on the
// host may not start: a release that fails, or the state of two versions. The
// staging directory holds both verified releases and the state copy, so the
// attempt is marked there before the new release goes on, and the next run of
// the verb, for whatever reason it was started, settles it first and without
// the network. A new release that came up is kept. Anything else is undone.

const (
	attemptName = "attempt.json"
	// restoredName says that the undoing got as far as putting the previous
	// release back on its whole state.
	restoredName = "restored.json"
	// reinstalledName says that the previous release is back on too. From here on
	// the state copy never replaces the data again: whatever is installed, someone
	// may have put it there since, and it may have been saving.
	reinstalledName = "reinstalled.json"
	// installingName says that the installation of the new release has begun, so that it
	// may have run on the data.
	installingName = "installing.json"
	// untouchedName says that nothing is installed yet. It goes once installingName is there.
	// Releases that made neither file cannot be told from one that is cut off before both.
	untouchedName = "untouched.json"
	// serviceName holds the service's environment, which can hold secrets: the
	// directory it is in is private to administrators.
	serviceName = keptsettings.FileName
)

// attempt is the update a staging directory belongs to.
type attempt struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Down is a service that was stopped before the update.
	Down bool `json:"down,omitempty"`
	// Restart is a service that ran and that the update stops next, or has stopped.
	// Whoever finds the update cut off starts it again.
	Restart bool `json:"restart,omitempty"`
}

// wentBack reports that undoing the attempt in work put back the state and the
// previous release. What is in the marks does not matter, only that they are there.
func (u *Updater) wentBack(work string) bool {
	return !u.mixed() && exists(filepath.Join(work, restoredName)) && exists(filepath.Join(work, reinstalledName))
}

// marked is apply, and then the mark that its package is on. Both the package and
// the state that went live before it are on the disk by then. Without the mark a
// later run may put the state back once more, but the service has to start.
func (u *Updater) marked(
	log *slog.Logger, mark string, apply func(context.Context, string) error,
) func(context.Context, string) error {
	return func(ctx context.Context, artifact string) error {
		if err := apply(ctx, artifact); err != nil {
			return err
		}
		err := u.flushInstalled()
		if err == nil {
			err = atomicfile.WriteFile(mark, []byte("{}\n"), 0o600)
		}
		if err != nil {
			log.ErrorContext(ctx, "that the release is back on could not be recorded",
				"event", "update.mark_failed", "error", err)
			return nil
		}
		u.step()
		return nil
	}
}

// forgetUndo removes from work what an undoing that was cut short left, for an
// attempt whose release came up after all. The folder becomes the rollback point,
// and there these would say that a rollback had begun.
func forgetUndo(work string) error {
	state := filepath.Join(work, stateName)
	var problems []error
	for _, path := range []string{
		state + begunSuffix, state + preparedSuffix, state + replacedSuffix,
		filepath.Join(work, currentName), filepath.Join(work, currentName) + ".partial",
		filepath.Join(work, restoredName), filepath.Join(work, reinstalledName),
	} {
		problems = append(problems, os.RemoveAll(path))
	}
	for n := range maxSince {
		problems = append(problems, os.RemoveAll(filepath.Join(work, since(n)+".partial")))
	}
	return errors.Join(errors.Join(problems...), syncDirs(work))
}

// saveService keeps the stopped service's environment in dir until the attempt
// has ended.
func (u *Updater) saveService(dir string) error {
	keeper, ok := u.systemMethod().(serviceKeeper)
	if !ok {
		return nil
	}
	environment := keeper.ServiceEnvironment()
	if len(environment) == 0 {
		return nil
	}
	encoded, err := json.Marshal(keptsettings.Settings{Environment: environment})
	if err != nil {
		return err
	}
	if err = atomicfile.WriteFile(filepath.Join(dir, serviceName), encoded, 0o600); err != nil {
		return fmt.Errorf("save the service's environment: %w", err)
	}
	if err = keptsettings.Point(u.Product.WindowsService, dir); err != nil {
		return err
	}
	u.step()
	return nil
}

// resumeService tells the method that a run that was cut short had stopped the
// service, and what that run saved in dir. Nothing here stops the settling: a
// service without its environment is better than one that stays down.
func (u *Updater) resumeService(ctx context.Context, log *slog.Logger, dir string) {
	keeper, ok := u.systemMethod().(serviceKeeper)
	if !ok {
		return
	}
	saved, err := u.savedEnvironment(dir)
	if err != nil {
		log.ErrorContext(ctx, "the service's saved environment cannot be read; if you had set one, set it again",
			"event", "update.service_environment_lost", "error", err)
	}
	keeper.ResumeService(saved)
	if len(saved) > 0 {
		kept := "saved"
		if !slices.Equal(keeper.ServiceEnvironment(), saved) {
			kept = "current"
		}
		log.InfoContext(ctx, "the service keeps one environment: the one saved before the update, or one set since",
			"event", "update.service_environment", "kept", kept)
	}
	if err = u.saveService(dir); err != nil {
		log.WarnContext(ctx, "the service's environment would not survive another cut",
			"event", "update.service_environment_unsaved", "error", err)
	}
}

func (u *Updater) savedEnvironment(dir string) ([]string, error) {
	root, err := openPrivateDir(dir, u.DataDirTrust)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var saved keptsettings.Settings
	if _, err = readCapped(root, serviceName, keptsettings.MaxBytes, &saved); err != nil {
		return nil, err
	}
	return saved.Environment, nil
}

// dropService removes the saved environment from dir, and what a cut while it
// was written left of it.
func (u *Updater) dropService(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var problems []error
	for _, entry := range entries {
		if entry.Name() == serviceName || strings.HasPrefix(entry.Name(), "."+serviceName+".") {
			problems = append(problems, os.Remove(filepath.Join(dir, entry.Name())))
		}
	}
	problems = append(problems, keptsettings.Forget(u.Product.WindowsService, dir))
	return errors.Join(problems...)
}

// closeAttempt ends the attempt in work: without its mark a later run can no
// longer undo it. The service has its environment again by now. The mark goes
// last, so that a later run finds what could not be removed.
func (u *Updater) closeAttempt(work string) error {
	return u.endAttemptRecord(work, func(path string) error { return os.Remove(path) })
}

// closeInstalled is closeAttempt for an update that is on. Its record becomes the one
// that the way back has yet to be kept ([Updater.keepRollbackPoint]).
func (u *Updater) closeInstalled(work string) error {
	return u.endAttemptRecord(work, func(path string) error {
		if err := renameDurably(path, filepath.Join(work, keepingName)); err != nil {
			return err // the attempt is open, and settling it asks for installingName
		}
		return errors.Join(os.RemoveAll(filepath.Join(work, installingName)), syncDirs(work))
	})
}

func (u *Updater) endAttemptRecord(work string, end func(path string) error) error {
	if err := errors.Join(u.dropService(work), u.forgetProgram()); err != nil {
		return err
	}
	if err := end(filepath.Join(work, attemptName)); err != nil {
		return err
	}
	u.step()
	return nil
}

// endWork closes the attempt in work and discards the folder, but for the package of
// running if that is needed for a repair.
func (u *Updater) endWork(ctx context.Context, log *slog.Logger, work, running string, moved bool) error {
	closed := errors.Join(letRoomGo(work), u.closeAttempt(work))
	if closed == nil {
		u.keepForRepair(ctx, log, filepath.Join(work, running), running)
	}
	return errors.Join(closed, u.discard(work, moved))
}

// errUpdateCutShort is the failure of an update whose own went with the run
// that was cut short.
var errUpdateCutShort = errors.New("it was cut short before the new release was healthy")

func syncDirs(paths ...string) error {
	for _, path := range paths {
		root, err := os.OpenRoot(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = errors.Join(syncDir(root, "."), root.Close())
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (u *Updater) stagingPrefix() string { return "." + u.Product.Name + "-update-" }

// markAttempt starts a, whose folder is work. From here until the mark is removed,
// a later run settles the update.
func (u *Updater) markAttempt(work string, a attempt) error {
	if err := writePrivate(filepath.Join(work, untouchedName), struct{}{}); err != nil {
		return err
	}
	// The files under work are on the disk; make sure their names are.
	if err := syncDirs(work, filepath.Join(work, a.From), filepath.Join(work, a.To), filepath.Dir(work)); err != nil {
		return err
	}
	// Nothing may be installed before this is on the disk: with the first mark back
	// after a power cut, a later run would remove the copy to go back to.
	if err := renameDurably(filepath.Join(work, disposableName), filepath.Join(work, attemptName)); err != nil {
		return err
	}
	if err := syncDirs(work); err != nil {
		return err
	}
	u.step()
	return u.saveUnsettled(a.From, a.To)
}

// markInstalling says that the installation of the new release begins.
func markInstalling(work string) error {
	if err := writePrivate(filepath.Join(work, installingName), struct{}{}); err != nil {
		return err
	}
	err := patiently(func() error { return os.Remove(filepath.Join(work, untouchedName)) })
	return errors.Join(err, syncDirs(work))
}

// untouched reports that the update in work was cut off before it installed anything. The
// data has only been saved to since, if at all, so the copy in work is the older one.
func untouched(work string) bool {
	return exists(filepath.Join(work, untouchedName)) && !exists(filepath.Join(work, installingName))
}

// saveUnsettled tells the daemon, which cannot see the staging directory, that
// an attempt is under way. The attempt's outcome replaces it.
func (u *Updater) saveUnsettled(from, to string) error {
	if err := SaveStatus(u.DataDir, Status{
		At: time.Now().UTC(), Outcome: OutcomeUnsettled, From: from, To: to,
	}); err != nil {
		return err
	}
	u.step()
	return nil
}

// cutShortUpdate finds a marked attempt in the verb's place. Only a
// directory that is the verb's own counts: anyone may be able to create one
// there.
func (u *Updater) cutShortUpdate() (work string, a attempt, found bool) {
	entries, err := os.ReadDir(u.place)
	if err != nil {
		return "", attempt{}, false
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), u.stagingPrefix()) {
			continue
		}
		dir := filepath.Join(u.place, entry.Name())
		if readPrivate(dir, attemptName, u.DataDirTrust, &a) == nil {
			return dir, a, true
		}
	}
	return "", attempt{}, false
}

// Unfinished reports an update or a rollback that was cut short. A product that
// decides itself whether its scheduled run has anything to do ([Due]) asks this
// first: such a run has, whatever the mode is and with no request waiting.
func Unfinished(product Product, dataDir string, trust securedir.Options) bool {
	u, err := lookAt(product, dataDir, "", trust)
	return errors.Is(err, errOtherFolder) || err == nil && u.unfinished()
}

// lookAt is an Updater that only answers what earlier runs left behind. running
// may be empty where it is not known.
func lookAt(product Product, dataDir, running string, trust securedir.Options) (*Updater, error) {
	u := &Updater{Product: product, DataDir: dataDir, DataDirTrust: trust, Running: running}
	return u, u.findPlace()
}

// unfinished reports an update or a rollback that was cut short.
func (u *Updater) unfinished() bool {
	dir, _ := u.unfinishedFolder()
	_, _, keeping := u.keepCutShort()
	return dir != "" || keeping
}

// unfinishedFolder is the folder an update or a rollback that was cut short is
// finished from, or empty. An update that is on, and of which only the way back is
// still to be kept, has none: the data does not wait for that. Only the verb's own
// folders count, never what the service account can write.
func (u *Updater) unfinishedFolder() (string, error) {
	if _, err := os.ReadDir(u.place); err != nil {
		return "", err
	}
	if work, _, found := u.cutShortUpdate(); found {
		return work, nil
	}
	if u.revertCutShort() {
		return u.rollbackDir(), nil
	}
	return "", nil
}

// comesUp reports whether version is running healthy, starting the service if
// it is not up yet. One that is up is given its time first: it may be busy with
// its data, and stopping it then could cost a release that is in order.
func (u *Updater) comesUp(ctx context.Context, log *slog.Logger, version string) bool {
	limit := time.Now().Add(StartLimit)
	err := u.Health(ctx, version)
	if err != nil {
		err = u.startHealthy(ctx, version, limit)
	}
	again := !errors.Is(err, errStartSilent) && time.Until(limit) >= cmp.Or(u.HealthTimeout, HealthTimeout)
	if err != nil && again {
		// It may run and never answer, and Start leaves one that runs alone.
		if err = u.stop(ctx); err == nil {
			err = u.startHealthy(ctx, version, limit)
		}
	}
	if err != nil {
		log.WarnContext(ctx, "the installed release does not come up", "event", "update.not_healthy",
			"version", version, "error", err)
	}
	return err == nil
}

// reinstall puts the package of a release that is up on again, on the state it
// has. The package manager may have been cut off too: a release can run while
// dpkg has it on record as half installed, and refuses everything else.
func (u *Updater) reinstall(
	ctx context.Context, work, version string, apply func(context.Context, string) error,
) error {
	artifact, err := u.toPutOn(ctx, filepath.Join(work, version), version)
	if errors.Is(err, errPackagesBusy) {
		return u.packagesWait(ctx, err, true, false) // the caller has seen it run on these data
	}
	if err != nil {
		return err
	}
	if err = u.stop(ctx); err != nil {
		return fmt.Errorf("stop the service: %w", err)
	}
	if err = u.install(ctx, u.putOn(version, apply), artifact, version); err != nil {
		// This program and this data belong together, so it runs on without the repair.
		return u.startUnrepaired(ctx, fmt.Errorf("repair the installation of %s: %w", version, err))
	}
	return nil
}

// keepLater settles an attempt under a release that someone installed since it
// was cut short, which neither release of the attempt may replace. The state is
// left as it is, since that release may have been saving to it, unless it is of
// two versions: then nothing has run on it, and restore puts a whole one back.
// If the release does not come up, the attempt stays open and an administrator
// has to act: nothing here can tell what the state is worth to them.
func (u *Updater) keepLater(ctx context.Context, log *slog.Logger, running string, restore func() error) error {
	log.InfoContext(ctx, "a release was installed since; it stays", "event", "update.superseded", "version", running)
	if exists(filepath.Join(u.DataDir, MixedName)) {
		if err := u.stop(ctx); err != nil {
			return fmt.Errorf("stop the service: %w", err)
		}
		if err := restore(); err != nil {
			return fmt.Errorf("restore the state copy: %w", err)
		}
	}
	// Installing it dropped the service's environment, which only a start gives
	// back. The service may well be up without it.
	if keeper, ok := u.systemMethod().(serviceKeeper); ok && len(keeper.ServiceEnvironment()) > 0 {
		if err := u.Method.Start(ctx); err != nil {
			return says(fmt.Errorf("start the service: %w", err), textNotStarted, nil)
		}
	}
	if !u.comesUp(ctx, log, running) {
		return says(fmt.Errorf("%s was installed since and does not come up; check its log, or install a release that does", running),
			textNotRunning, apierr.Values{"version": running})
	}
	return u.flushInstalled()
}

// newerInstalled is outcome with its codes: it was cut short, and version stays.
func newerInstalled(outcome error, version string) error {
	return says(says(outcome, textCutShort, nil), textNewerInstalled, apierr.Values{"version": version})
}

// superseded is the outcome of an attempt that ended under a release installed since. If
// its folder could not be cleared away it is no longer ErrSuperseded, which counts
// as a success: the next run finds the attempt again.
func superseded(outcome error, folder string, closing ...error) error {
	if err := errors.Join(closing...); err != nil {
		return says(fmt.Errorf("%s, but %s could not be cleared away (%w); remove that folder, or run the update again",
			outcome.Error(), folder, err), textLeftover, apierr.Values{"folder": folder})
	}
	return outcome
}

// resume settles the attempt in work. It runs under the run lock.
func (u *Updater) resume(ctx context.Context, log *slog.Logger, work string, a attempt) (string, error) {
	log = log.With("from", a.From, "to", a.To, "method", u.Method.Name())
	log.WarnContext(ctx, "an update was cut short; settling it", "event", "update.resumed")
	ctx = context.WithoutCancel(ctx)

	u.down, u.settles = a.Down, true
	u.served = exists(filepath.Join(work, servedName))
	u.resumeService(ctx, log, work)

	running, back := strings.TrimPrefix(u.Running, "v"), u.wentBack(work)
	// A run that was cut short had settled that the data stay, and moved the copy.
	back = back || !u.mixed() && u.movedBefore(work, a)
	if err := u.settleMark(running == a.To); err != nil {
		return "", err
	}
	if untouched(work) && u.mixed() {
		// Another update was replacing the data, in a place that they were in meanwhile.
		return "", u.mixedWithoutFolder()
	}
	// Someone put any of these on by hand. A release that is neither of the two is
	// left on data of two versions only if it is the later one: undoing the
	// attempt gives that data back whole.
	neither := running != a.To && running != a.From && !u.mixed()
	later := Newer(running, a.To) || neither || back && running == a.To || untouched(work) && running != a.From

	if busy := u.packagesHeld(ctx); busy != nil {
		// Undoing puts the older data back before the older release, so no cut leaves that one on
		// newer data. Somebody who installed it by hand has started it on them.
		return "", u.packagesWait(ctx, busy, !later && running == a.From, later)
	}
	sayWaiting(ctx, log, u.DataDir, nil)
	// The update had installed nothing, so the copy in work is the older data and never goes
	// back. If the program doesn't say its version, the package from before goes on again.
	never := untouched(work)
	if never && running == a.From {
		if installed, err := u.installedVersion(ctx); err == nil {
			running = installed
		}
	}
	if never && running != a.From {
		return "", u.endUntouched(ctx, log, work, running, a)
	}
	if later {
		return "", u.endAttempt(ctx, log, work, running, a)
	}
	switch {
	case u.mixed():
	case running == a.To && u.comesUp(ctx, log, a.To):
		if err := u.reinstall(ctx, work, a.To, u.Method.Apply); err != nil {
			return "", u.notReinstalled(a, err, a.To, "")
		}
		older := u.liveState() == liveOlder || exists(filepath.Join(work, restoredName))
		same := older && u.replacedTheSame(work)
		where, moved := keptCopy{}, true
		if !same {
			where, moved = u.keepReplaced(ctx, log, work, a.To, u.served)
		}
		if !moved {
			return "", errAsideFailed(a.To+" is installed", work)
		}
		if err := errors.Join(forgetUndo(work), u.unmarkLive()); err != nil {
			return "", err
		}
		if err := u.installed(ctx, log, work, a); err != nil || !older {
			return a.To, err
		}
		if same {
			return "", &unfinishedError{from: a.From, to: a.To, running: running}
		}
		return "", olderDataError{to: a.To, from: a.From, where: where}
	case running == a.From && (back || never || u.comesUp(ctx, log, a.From)):
		// The service has been saving since: the state copy is the older one. If it
		// is not up, its package goes on again, and that is all there is to try. So it is
		// if the update had installed nothing, whether it comes up or not.
		if err := u.reinstall(ctx, work, a.From, u.Method.Reapply); err != nil {
			err = u.notReinstalled(a, err, a.From, u.beforeIn(work))
			if never && !errors.Is(err, errPackagesWait) {
				err = u.cutOff(a.To, err)
			}
			return "", err
		}
		u.tellUndone(ctx)
		if err := u.flushInstalled(); err != nil {
			return "", err
		}
		where, moved := u.keepBefore(ctx, log, work, a, a.To, exists(filepath.Join(work, restoredName)))
		mayRun := u.stopAgain(ctx, log)
		return "", errors.Join(mayRun,
			u.cutOff(a.To, u.saysChecked(a.From, where.says(says(
				fmt.Errorf("%w: the update to %s was cut short, and %s is still running%s%s", ErrRolledBack, a.To, a.From, where, u.checkedText(a.From)),
				textCutShort, nil)))),
			u.unmarkLive(), u.endWork(ctx, log, work, a.From, moved))
	}
	previous, err := u.toPutOn(ctx, filepath.Join(work, a.From), a.From)
	if err != nil {
		if missing, ok := errors.AsType[*noPackageError](err); ok {
			return "", missing.cannotUndo(a.To, u.mixed())
		}
		return "", u.packagesWait(ctx, err, running == a.From, false)
	}
	cause := errUpdateCutShort
	if u.neverOn(ctx, log, work, a) {
		cause = &undoneError{error: errUpdateCutShort, cause: CauseCutShort}
	}
	return "", u.undoFailed(ctx, log, work, previous, a, cause, nil)
}

// notReinstalled is why the attempt a stays open although version, one of its releases, is
// installed. before is where the copy of the data from before the update is.
func (u *Updater) notReinstalled(a attempt, err error, version, before string) error {
	missing, ok := errors.AsType[*noPackageError](err)
	switch {
	case ok:
		return missing.saysWayOut(fmt.Errorf("the update to %s was cut short and cannot be finished: %w. %s", a.To, missing, missing.byHand(a.To)), a.To)
	case version == a.From && !errors.Is(err, errPackagesWait):
		return says(says(fmt.Errorf("the update to %s was cut short, and %s does not come up: %w; "+
			"its data is left as it is, and the copy from before the update is in %s", a.To, version, err, before),
			textCutShort, nil), textDataKept, apierr.Values{"folder": before})
	default:
		return err
	}
}

// neverOn reports that the update in work was cut off before the new release was on: the
// installed program is still the one from before. It does not have to come up for that. A
// package that was cut off may have removed its service, say. Its file is there: this run is
// that program, or was started by one that had put it back ([CLI.putBack]). Once the new
// release has served, or an undoing has put the data back, it tells nothing.
func (u *Updater) neverOn(ctx context.Context, log *slog.Logger, work string, a attempt) bool {
	if strings.TrimPrefix(u.Running, "v") == a.To || u.served || u.mixed() || exists(filepath.Join(work, restoredName)) {
		return false
	}
	installed, err := u.installedVersion(ctx)
	if err != nil {
		log.WarnContext(ctx, "the installed program does not say its version, so the update counts as failed",
			"event", "update.installed_unknown", "error", err)
	}
	return err == nil && installed == a.From
}

// installedVersion asks the installed program itself: this run can be another program.
func (u *Updater) installedVersion(ctx context.Context) (string, error) {
	if u.askInstalled != nil {
		return u.askInstalled()
	}
	if method, ok := u.systemMethod().(interface{ program() string }); ok {
		return reportedVersion(ctx, method.program())
	}
	exe, err := thisBinary()
	if err != nil {
		return "", err
	}
	return reportedVersion(ctx, exe)
}

// endUntouched ends an attempt that installed nothing, under running, which was installed
// since. That one and its data have nothing to do with it.
func (u *Updater) endUntouched(ctx context.Context, log *slog.Logger, work, running string, a attempt) error {
	if err := u.dropRoom(work); err != nil {
		return err
	}
	if err := u.startAgain(ctx); err != nil {
		return says(says(fmt.Errorf("the update to %s was cut short; start the service: %w", a.To, err), textCutShort, nil), textNotStarted, nil)
	}
	u.forgetPassed(ctx, running)
	u.tellUndone(ctx)
	return superseded(
		newerInstalled(fmt.Errorf("the update to %s was cut short before it began; %w: %s", a.To, ErrSuperseded, running), running),
		work, u.unmarkLive(), u.endWork(ctx, log, work, running, true))
}

// endAttempt ends an attempt under running, which someone installed since.
func (u *Updater) endAttempt(ctx context.Context, log *slog.Logger, work, running string, a attempt) error {
	// First: if that release does not come up, the attempt stays open for as long as it takes.
	if err := u.dropRoom(work); err != nil {
		return err
	}
	state, newer := filepath.Join(work, stateName), filepath.Join(work, currentName)
	// Of two versions, keepLater puts it back.
	restored := u.mixed() || exists(filepath.Join(work, restoredName))
	if !exists(newer) {
		newer = "" // undo could not keep it, which AfterRestore is told this way
	}
	if err := u.keepLater(ctx, log, running, func() error {
		return u.restoreState(ctx, state, running, a.From, "", u.adapt(ctx, newer))
	}); err != nil {
		before := u.beforeIn(work)
		return says(says(fmt.Errorf("the update to %s was cut short: %w; the copy of the data from before it is in %s", a.To, err, before),
			textCutShort, nil), textDataKept, apierr.Values{"folder": before})
	}
	u.forgetPassed(ctx, running)
	u.tellUndone(ctx)
	if restored && u.replacedTheSame(work) {
		return superseded(&unfinishedError{from: a.From, to: a.To, running: running}, work,
			u.unmarkLive(), u.endWork(ctx, log, work, running, true))
	}
	where, moved := u.keepBefore(ctx, log, work, a, running, restored)
	return superseded(
		where.says(newerInstalled(fmt.Errorf("the update to %s was cut short; %w: %s%s", a.To, ErrSuperseded, running, where), running)), work,
		u.unmarkLive(), u.endWork(ctx, log, work, running, moved))
}

// olderDataError is ErrSuperseded for the release of the attempt itself: undoing
// was cut short once the data had gone back, and the release stays, because the
// other way the data would be replaced once more.
type olderDataError struct {
	to, from string
	where    keptCopy
}

func (e olderDataError) Error() string {
	where := e.where.String()
	if where == "" {
		where = " (no copy could be made of the data it was running on)"
	}
	return fmt.Sprintf("the update to %s failed and undoing it was cut short; %s comes up now and stays, "+
		"but on the data from before the update, when %s was running%s", e.to, e.to, e.from, where)
}
func (olderDataError) Unwrap() error { return ErrSuperseded }
