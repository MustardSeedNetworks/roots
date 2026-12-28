// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// After a successful update the verb keeps a rollback point in a directory only
// it can write ([workPlace]): the previous release's
// verified artifact and its proofs, the new release's (so a rollback that
// fails can go forward again), and the state copy taken before the update.
// One generation is kept; the next update replaces it. An administrator's
// rollback request restores that release together with that state: the old
// binary only ever runs on the state it last ran on, so anything saved since
// the update is discarded (the UI says so, using RollbackPoint.At), except
// the update choice and what Product.KeepOnRollback names, which keep their
// current value. After a
// rollback the release it replaced is held: a scheduled automatic run does
// not reinstall it, and only an explicit install request does.
//
// Nothing the service account can write decides what is restored. The verb
// trusts the directory only while it owns it and nobody else can write it,
// takes the versions from its point.json, derives the asset names from the
// install method, and verifies both artifacts again, offline, before it
// stops the service.
//
// On unix the directory is 0700 and the verb's own. On Windows it is a
// pkg/securedir tree: the data directory's parent may be %ProgramData%, where
// any user may add entries, so it takes nothing from its parent and is
// verified before anything in it is read.

// RollbackName is the daemon-readable copy of the rollback point, for the UI.
// The verb writes it; nothing privileged reads it.
const RollbackName = "update-rollback.json"

const (
	pointName    = "point.json"
	holdName     = "hold.json"
	askedName    = "asked.json"
	previousName = "previous"
	nextName     = "next"
	// usedName is the point once it is used up, while the rest is removed.
	usedName    = "used.json"
	stateName   = "state"
	currentName = "current"
	forwardName = "forward.json"
	// previousOnName and nextOnName say that the release a rollback restores, or
	// the one it goes forward to again, is on and on its own state. The other one
	// is then there only if someone installed it since.
	previousOnName = "previous-on.json"
	nextOnName     = "next-on.json"
	// forwardStateName is the newer state as BeforeForward left it.
	forwardStateName = "forward"
)

// askedMark is what askedName holds. An update writes one too if it found the service
// stopped, for a run that finds its own record damaged.
type askedMark struct {
	// Down is a service that was stopped before the run.
	Down bool `json:"down,omitempty"`
}

func writeAsked(dir string, down bool) error {
	raw, err := json.Marshal(askedMark{Down: down})
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(dir, askedName), raw, 0o600)
}

// ErrNoRollbackPoint reports a rollback asked for when no update this verb
// installed can be undone: none was kept, it was used, or the running version
// is not the one it replaced.
var ErrNoRollbackPoint = errors.New("there is no update to roll back")

// ErrHeld reports a scheduled automatic run that found only the release an
// administrator rolled back, or one whose update failed and was undone
// ([LoadUndoneUpdate], which also says for how long).
var ErrHeld = errors.New("the newest release is held; install it on request")

// RollbackPoint is the update that can be rolled back.
type RollbackPoint struct {
	// Version is the release a rollback restores.
	Version string `json:"version"`
	// ReplacedBy is the release the update installed, which is running.
	ReplacedBy string `json:"replacedBy"`
	// At is when the update ran; the state as it was then is restored.
	At time.Time `json:"at"`
}

// LoadRollbackPoint reads what the UI may offer to roll back while running is the
// installed release. found is false when there is nothing, and when another release was
// installed since: the update verb removes such a point in its next run.
func LoadRollbackPoint(dataDir, running string) (point RollbackPoint, found bool, err error) {
	found, err = readFile(dataDir, RollbackName, &point)
	if err != nil || !found {
		return RollbackPoint{}, found, err
	}
	if point.ReplacedBy != strings.TrimPrefix(running, "v") {
		return RollbackPoint{}, false, nil
	}
	return point, true, nil
}

// errCutShort is the cause given for a failed rollback whose own cause went
// with the run that was cut short.
var errCutShort = errors.New("it failed earlier, and putting the running release back was cut short")

type hold struct {
	Version string `json:"version"`
}

// stagingDir creates the private directory of a, which has not started yet.
func (u *Updater) stagingDir(a attempt) (string, error) {
	dir := filepath.Join(u.place, u.stagingPrefix()+rand.Text())
	if err := makePrivateDir(dir, u.DataDirTrust); err != nil {
		return "", fmt.Errorf("create the staging directory: %w", err)
	}
	err := markDisposable(dir, a)
	if err == nil && u.link != "" {
		err = u.recordFolder(dir)
	}
	if err != nil {
		return "", errors.Join(fmt.Errorf("mark the staging directory: %w", err), removeDisposable(dir, u.DataDirTrust))
	}
	return dir, nil
}

func (u *Updater) rollbackName() string { return "." + u.Product.Name + "-rollback" }

func (u *Updater) rollbackDir() string { return filepath.Join(u.place, u.rollbackName()) }

// forgetRollbackPoint removes the daemon's copy of the rollback point, or the page
// would go on offering it. A rollback without a point is refused in any case, so a
// failure is only logged.
func (u *Updater) forgetRollbackPoint(ctx context.Context) {
	if err := removeFile(u.DataDir, RollbackName); err != nil {
		u.log().ErrorContext(ctx, "going back is still offered, and cannot be done",
			"event", "update.rollback_offer_kept", "error", err)
	}
}

// held is the release an administrator rolled back, if any. An error is a record of one
// that cannot be read, or a place for it that this process cannot trust. It holds every
// release until somebody asks for an update.
func (u *Updater) held() (string, error) {
	var h hold
	folder, err := openPrivateDir(u.rollbackDir(), u.DataDirTrust)
	if err == nil {
		defer folder.Close()
		err = readMark(folder, holdName, &h)
		if err == nil && h.Version == "" {
			err = fmt.Errorf("%s names no release", filepath.Join(folder.Name(), holdName))
		}
	}
	return h.Version, ignoreMissing(err)
}

// step reports a change made by a rollback.
func (u *Updater) step() {
	if u.AfterStep != nil {
		u.AfterStep()
	}
}

// revertCutShort reports a rollback that was asked for, had started and did
// not finish.
func (u *Updater) revertCutShort() bool {
	folder, err := openPrivateDir(u.rollbackDir(), u.DataDirTrust)
	if err != nil {
		return false
	}
	defer folder.Close()
	var point RollbackPoint
	if readMark(folder, pointName, &point) != nil {
		return false
	}
	return slices.ContainsFunc([]string{askedName, stateName + begunSuffix, forwardName}, func(mark string) bool {
		_, err := folder.Lstat(mark)
		return err == nil
	})
}

// revertMarks are what says that a rollback had begun.
func (u *Updater) revertMarks() []string {
	dir := u.rollbackDir()
	return []string{filepath.Join(dir, askedName), filepath.Join(dir, stateName+begunSuffix), filepath.Join(dir, forwardName)}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// revert restores the rollback point: the previous release and the state it
// last ran on. It runs under the run lock, after the request was taken.
//
// It can be cut short after any change and run again: the state as it was
// before the rollback and the state it restores both stay whole in the rollback
// directory until the end, so a second run starts over, and a rollback that
// failed and was going forward again keeps going forward.
func (u *Updater) revert(ctx context.Context, log *slog.Logger, req *Request) (string, error) {
	running := strings.TrimPrefix(u.Running, "v")
	dir := u.rollbackDir()
	var point RollbackPoint
	if err := readPrivate(dir, pointName, u.DataDirTrust, &point); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrNoRollbackPoint
		}
		return "", fmt.Errorf("read the rollback point: %w", err)
	}
	if req != nil && req.Version != point.Version {
		// An update since then has made another one, which nobody approved.
		return "", refusedError{
			why:   fmt.Sprintf("it was asked for version %q, and the one kept is %s", req.Version, point.Version),
			cause: ErrRollbackRefused,
		}
	}
	log = log.With("from", point.ReplacedBy, "to", point.Version, "method", u.Method.Name())
	if u.revertCutShort() {
		var asked askedMark
		if err := readPrivate(dir, askedName, u.DataDirTrust, &asked); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.WarnContext(ctx, "whether the service was stopped before is not known", "event", "update.asked_unread", "error", err)
		}
		u.down = asked.Down
		u.resumeService(ctx, log, dir)
	}
	if u.revertCutShort() && !u.mixed() {
		// It was cut off before it replaced anything, or after.
		if err := u.giveMarkBack(); err != nil {
			return "", err
		}
	}
	later := u.revertCutShort() && u.installedSince(point, running)
	if busy := u.packagesHeld(ctx); busy != nil {
		if !u.revertCutShort() {
			return "", refusedError{why: busy.Error() + ". Nothing was changed. Try again when it is done", cause: busy}
		}
		live, untouched := u.liveState(), !u.replacedIn(dir) && !exists(filepath.Join(dir, forwardName))
		return "", u.packagesWait(context.WithoutCancel(ctx), busy,
			!later && running == point.ReplacedBy && (untouched || live == liveNewer), later)
	}
	sayWaiting(ctx, log, u.DataDir, nil)
	if later {
		return "", u.endUnderLater(context.WithoutCancel(ctx), log, point, running)
	}
	if exists(filepath.Join(dir, forwardName)) {
		next, err := u.toPutOn(ctx, filepath.Join(dir, nextName), point.ReplacedBy)
		if err == nil {
			err = u.goForward(context.WithoutCancel(ctx), log, point, next, errCutShort)
			if running != point.Version || !u.revertCutShort() || u.whole(ctx, running) != nil {
				return "", err
			}
			log.ErrorContext(ctx, "the newer release cannot go on again", "event", "update.forward_failed", "error", err)
		} else if running != point.Version || errors.Is(err, errPackagesBusy) {
			return "", notRolledBackYet(point, err)
		}
		// Somebody has installed the older release, so the rollback goes on after all.
		return u.repairRevert(context.WithoutCancel(ctx), log, point)
	}
	// Without the mark that the data was being replaced, the release itself says it.
	if running == point.Version && (exists(filepath.Join(dir, stateName+begunSuffix)) || u.liveState() == liveOlder) {
		return u.repairRevert(context.WithoutCancel(ctx), log, point)
	}
	if running == point.ReplacedBy && u.replacedIn(dir) {
		if _, unusable := u.verifyKept(filepath.Join(dir, previousName), point.Version); unusable != nil {
			// The older release cannot go on any more, and its data may be live.
			next, err := u.toPutOn(ctx, filepath.Join(dir, nextName), running)
			if err != nil {
				return "", notRolledBackYet(point, err)
			}
			return "", u.goForward(context.WithoutCancel(ctx), log, point, next, notUsable(point.Version, unusable))
		}
	}
	cut := u.revertCutShort()
	previous, next, err := u.prepareRevert(ctx, log, point, running)
	if err != nil {
		if cut {
			err = errors.Join(err, u.startNowOrLater(context.WithoutCancel(ctx)))
		}
		err = errors.Join(err, os.RemoveAll(filepath.Join(dir, askedName)))
		// Once a run has begun to replace things, only the copy may have it.
		if !exists(filepath.Join(dir, stateName+begunSuffix)) {
			err = errors.Join(err, u.dropService(dir))
		}
		return "", err
	}
	ctx = context.WithoutCancel(ctx)
	if u.replacedIn(dir) && !u.mixed() {
		if err = u.keepSince(dir); err != nil {
			err = u.startUnreplaced(ctx, u.liveState(), err)
			return "", says(says(fmt.Errorf("the rollback to %s is not finished: %w; the copies of the data are in %s", point.Version, err, dir),
				textCutShort, nil), textDataKept, apierr.Values{"folder": dir})
		}
	}
	err = u.restoreState(ctx, filepath.Join(dir, stateName), running, point.Version, liveOlder,
		u.adapt(ctx, filepath.Join(dir, currentName)))
	if err == nil {
		err = u.install(ctx, u.marked(log, filepath.Join(dir, previousOnName), u.Method.Reapply), previous, point.Version)
	}
	if errors.Is(err, errPackagesBusy) {
		return "", unfinishedRollback(point, err)
	}
	if err != nil {
		log.ErrorContext(ctx, "rollback failed; restoring", "event", "update.revert_failed", "error", err)
		return "", u.goForward(ctx, log, point, next, err)
	}
	return point.Version, u.finishRevert(ctx, log, point)
}

// unfinishedRollback is a rollback, or the way back from one that failed, whose package could
// not go on yet. The next run finishes it.
func unfinishedRollback(point RollbackPoint, err error) error {
	return says(fmt.Errorf("the rollback to %s is not finished, and the next run goes on with it: %w", point.Version, err),
		textTriedAgain, nil)
}

// installedSince reports that someone installed the running release after the
// rollback was cut short. One that is neither of the two is left on data of two
// versions only if it is the later one.
func (u *Updater) installedSince(point RollbackPoint, running string) bool {
	dir := u.rollbackDir()
	switch {
	case Newer(running, point.ReplacedBy):
		return true
	case u.mixed():
		return false
	case running == point.Version:
		return exists(filepath.Join(dir, nextOnName))
	case running == point.ReplacedBy:
		return !exists(filepath.Join(dir, forwardName)) && exists(filepath.Join(dir, previousOnName))
	default:
		return true
	}
}

// endUnderLater ends a rollback that was cut short under a release installed
// since. State of two versions is replaced by the one from before the rollback.
func (u *Updater) endUnderLater(ctx context.Context, log *slog.Logger, point RollbackPoint, running string) error {
	dir, data, older := u.rollbackDir(), "", u.liveState() == liveOlder
	if older {
		data = ", on the data " + point.Version + " had"
	}
	err := u.keepLater(ctx, log, running, func() error {
		state := u.forwardState(ctx, log, filepath.Join(dir, currentName))
		return u.restoreState(ctx, state, point.Version, running, liveNewer, nil)
	})
	if err != nil {
		return says(says(fmt.Errorf("the rollback to %s was cut short: %w; the copies of the data are in %s", point.Version, err, dir),
			textCutShort, nil), textDataKept, apierr.Values{"folder": dir})
	}
	u.forgetRollbackPoint(ctx)
	u.step()
	if !older {
		// What it holds is live, or went on being used.
		if err = os.RemoveAll(filepath.Join(dir, currentName)); err != nil {
			return says(fmt.Errorf("the rollback to %s was cut short: %w", point.Version, err), textCutShort, nil)
		}
	}
	where, moved := u.keepReplaced(ctx, log, dir, point.ReplacedBy, false)
	if !moved {
		return errAsideFailed("the rollback to "+point.Version+" was cut short; "+running+" stays"+data, dir)
	}
	return superseded(
		where.says(newerInstalled(
			fmt.Errorf("the rollback to %s was cut short; %w: %s%s%s", point.Version, ErrSuperseded, running, data, where), running)), dir,
		u.dropPoint(ctx, log, dir, "", running, u.revertMarks()...), os.RemoveAll(dir), u.unmarkLive())
}

// adapt is AfterRestore for restoreState. An attempt after one that was cut
// short also carries over what the service, if it was started in between, has
// saved since newer was taken.
func (u *Updater) adapt(ctx context.Context, newer string) func(prepared string, again, whole bool) error {
	if u.AfterRestore == nil {
		return nil
	}
	return func(prepared string, again, whole bool) error {
		if err := u.AfterRestore(ctx, newer, prepared); err != nil || !again || !whole || newer == u.DataDir {
			return err
		}
		return u.AfterRestore(ctx, u.DataDir, prepared)
	}
}

// forwardState returns the copy of the newer state to put back when a rollback
// failed: current, or one that BeforeForward has changed. That one is finished
// before anything goes live, so that a cut later on does not lose what the hook
// did: the older state it reads is gone by then.
func (u *Updater) forwardState(ctx context.Context, log *slog.Logger, current string) string {
	forward := filepath.Join(filepath.Dir(current), forwardStateName)
	if u.BeforeForward == nil {
		return current
	}
	if u.liveState() != liveOlder {
		if exists(forward) {
			return forward
		}
		return current
	}
	// The older release may have changed its state since an earlier attempt.
	partial := forward + ".partial"
	err := errors.Join(os.RemoveAll(partial), os.RemoveAll(forward), os.RemoveAll(forward+begunSuffix))
	if err == nil {
		err = copyTree(current, partial, u.stays, u.step)
	}
	if err == nil {
		err = u.BeforeForward(ctx, u.DataDir, filepath.Join(filepath.Dir(current), stateName), partial)
	}
	if err == nil {
		err = u.flushInstalled(partial)
	}
	if err == nil {
		err = errors.Join(rename(partial, forward), syncDirs(filepath.Dir(forward)))
	}
	if err != nil {
		// The newer release has to come back, with these changes or without.
		log.ErrorContext(ctx, "what changed on the older release could not be carried over",
			"event", "update.forward_hook_failed", "error", err)
		return current
	}
	u.step()
	return forward
}

// keepCurrentState copies the state the rollback replaces into the rollback
// directory. A copy already there is from before a rollback that was cut
// short, and is the only whole one.
func (u *Updater) keepCurrentState(dir string) error {
	return u.keepLive(filepath.Join(dir, currentName))
}

// keepLive copies the live state to current unless a copy is there.
func (u *Updater) keepLive(current string) error {
	if exists(current) {
		return nil
	}
	partial := current + ".partial"
	if err := errors.Join(u.failing(current), os.RemoveAll(partial)); err != nil {
		return err
	}
	if err := CopyState(u.DataDir, partial, u.Product.KeepOnRollback...); err != nil {
		return errors.Join(err, os.RemoveAll(partial))
	}
	u.step()
	if err := rename(partial, current); err != nil {
		return err
	}
	u.step()
	return syncDirs(filepath.Dir(current))
}

// goForward undoes a rollback that failed with cause: it puts back the state
// the rollback replaced and the release that was running. The marker sends a
// second run straight here: the previous release has just failed.
func (u *Updater) goForward(
	ctx context.Context, log *slog.Logger, point RollbackPoint, next string, cause error,
) error {
	dir, running := u.rollbackDir(), point.ReplacedBy
	attempt, current := "the rollback to "+point.Version, filepath.Join(dir, currentName)
	live := u.liveState()
	refused := func(err error, state string) error {
		// The older release cannot work with the newer data.
		if strings.TrimPrefix(u.Running, "v") == running || live != liveNewer && !u.liveUnread() {
			err = u.startUnreplaced(ctx, live, err)
		}
		return restoreFailure(log, attempt, running, cause, err, false, state)
	}
	if marker := filepath.Join(dir, forwardName); !exists(marker) {
		if err := atomicfile.WriteFile(marker, []byte("{}\n"), 0o600); err != nil {
			return refused(err, current)
		}
		u.step()
	}
	if err := u.stop(ctx); err != nil {
		return refused(fmt.Errorf("stop the service: %w", err), current)
	}
	if err := u.waitForHolder(ctx, dataStays); err != nil {
		return refused(err, current)
	}
	// Once the newer release runs on its state again, that state is ahead of
	// every copy, and only the package may need repair.
	nextOn := filepath.Join(dir, nextOnName)
	if !exists(nextOn) && (u.liveState() != liveNewer || strings.TrimPrefix(u.Running, "v") != running) {
		if !u.mixed() {
			err := u.shutOut(ctx, false)
			if err == nil {
				err = u.keepSince(dir)
			}
			if err != nil {
				err = errors.Join(err, u.giveMarkBack())
				return refused(err, current)
			}
		}
		state := u.forwardState(ctx, log, current)
		if err := u.restoreState(ctx, state, point.Version, running, liveNewer, nil); err != nil {
			return refused(fmt.Errorf("restore the state copy: %w", err), state)
		}
	}
	if err := u.install(ctx, u.marked(log, nextOn, u.putOn(running, u.Method.Apply)), next, running); err != nil {
		if errors.Is(err, errPackagesBusy) {
			return unfinishedRollback(point, errors.Join(cause, err))
		}
		return restoreFailure(log, attempt, running, cause, err, true, current)
	}
	if err := u.flushInstalled(); err != nil {
		return errors.Join(cause, err)
	}
	u.forgetRollbackPoint(ctx)
	u.step()
	// That one is live again. What the older release saved is not.
	if err := os.RemoveAll(current); err != nil {
		return errors.Join(cause, err)
	}
	where, moved := u.keepReplaced(ctx, log, dir, point.Version, false)
	mayRun := u.stopAgain(ctx, log)
	if !moved {
		return errors.Join(mayRun, errAsideFailed(fmt.Sprintf("%s failed and %s was restored", attempt, running), dir), cause)
	}
	return errors.Join(mayRun, u.saysChecked(running, where.says(
		fmt.Errorf("%s failed and %s %s%s%s: %w", attempt, running, u.backText(running), where, u.checkedText(running), cause))),
		u.dropPoint(ctx, log, dir, filepath.Join(dir, nextName), running, u.revertMarks()...), os.RemoveAll(dir), u.unmarkLive())
}

// prepareRevert does what comes before the state is replaced, and returns the
// kept packages of the two releases. The request that asked for the rollback is
// already gone, so a mark says that it still has to be done; it stays when this
// is cut short, and the caller removes it on an error.
func (u *Updater) prepareRevert(
	ctx context.Context, log *slog.Logger, point RollbackPoint, running string,
) (previous, next string, err error) {
	dir := u.rollbackDir()
	prevParts, okPrev := parseVersion(point.Version)
	runParts, okRun := parseVersion(running)
	if !okPrev || !okRun || point.ReplacedBy != running || !isNewer(runParts, prevParts) {
		return "", "", fmt.Errorf("%w: the kept point restores %s over %s, and %s is running",
			ErrNoRollbackPoint, point.Version, point.ReplacedBy, running)
	}
	if previous, err = u.verifyKept(filepath.Join(dir, previousName), point.Version); err != nil {
		return "", "", err
	}
	if next, err = u.verifyKept(filepath.Join(dir, nextName), running); err != nil {
		return "", "", err
	}
	if err = checkKeptState(dir); err != nil {
		return "", "", err
	}
	// One that was cut short has the service stopped already and its copies made,
	// and only finishing it starts the service again.
	if !u.revertCutShort() {
		if err = u.checkPointFolder(); err != nil {
			// The cause is for the codes of the status only: it holds nothing that a caller asks for.
			return "", "", refusedError{why: err.Error(), cause: err}
		}
		// The operator's update choice survives the rollback, so it must be one
		// the restored release can read.
		if _, err = LoadSettings(u.DataDir); err != nil {
			return "", "", err
		}
		copies := uint64(rollbackCopies)
		if u.BeforeForward != nil {
			copies++
		}
		if err = u.checkRoom(copies, 0); err != nil {
			return "", "", err
		}
		if err = u.checkServiceDirs(ctx); err != nil {
			return "", "", err
		}
	}
	log.InfoContext(ctx, "rollback started", "event", "update.revert_started")
	if !u.revertCutShort() {
		if u.down, err = u.downOnPurpose(ctx); err != nil {
			return "", "", err
		}
		if err = writeAsked(dir, u.down); err != nil {
			return "", "", err
		}
		u.step()
	}

	interruptible := ctx
	ctx = context.WithoutCancel(ctx)
	if err = u.stop(ctx); err != nil {
		return "", "", errors.Join(fmt.Errorf("stop the service: %w", err), u.startNowOrLater(ctx))
	}
	if err = u.waitForHolder(interruptible, notRolledBack); err != nil {
		return "", "", errors.Join(err, u.startNowOrLater(ctx))
	}
	if !exists(filepath.Join(dir, stateName+begunSuffix)) {
		// A copy left by an attempt that replaced nothing is out of date.
		err = errors.Join(u.saveService(dir), os.RemoveAll(filepath.Join(dir, currentName)), u.unmarkLive())
	}
	if err == nil {
		err = u.shutOut(ctx, false)
	}
	if err == nil {
		err = u.keepCurrentState(dir)
	}
	if err != nil {
		err = fmt.Errorf("copy the state directory: %w", err)
		if markErr := u.giveMarkBack(); markErr != nil {
			return "", "", errors.Join(err, u.startLater(fmt.Errorf("the service stays stopped, because it would refuse to start: %w", markErr)))
		}
		return "", "", errors.Join(err, u.startNowOrLater(ctx))
	}
	return previous, next, nil
}

// checkKeptState refuses a rollback directory without the state copy. One that
// cannot be read at the moment is still a rollback point.
func checkKeptState(dir string) error {
	switch info, err := os.Lstat(filepath.Join(dir, stateName)); {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("read the kept state copy: %w", err)
	case err != nil || !info.IsDir():
		return fmt.Errorf("%w: the kept state copy is missing", ErrNoRollbackPoint)
	default:
		return nil
	}
}

// repairRevert ends a rollback that was cut short with the previous release on
// its state and running. The package manager may not have been done with it, so
// its package goes on again; failing that, the rollback failed.
func (u *Updater) repairRevert(ctx context.Context, log *slog.Logger, point RollbackPoint) (string, error) {
	dir := u.rollbackDir()
	previous, err := u.toPutOn(ctx, filepath.Join(dir, previousName), point.Version)
	if err != nil {
		return "", notRolledBackYet(point, err)
	}
	// Only needed if this fails.
	next, noNext := u.verifyKept(filepath.Join(dir, nextName), point.ReplacedBy)
	if err = u.stop(ctx); err != nil {
		return "", fmt.Errorf("stop the service: %w", err)
	}
	// Both are data that the older release does not work on.
	if u.mixed() || u.liveState() == liveNewer {
		if err = u.olderAgain(ctx, point); err != nil {
			return "", unfinishedRollback(point, err)
		}
	}
	if err = u.install(ctx, u.marked(log, filepath.Join(dir, previousOnName), u.putOn(point.Version, u.Method.Reapply)), previous, point.Version); err != nil {
		if errors.Is(err, errPackagesBusy) {
			return "", unfinishedRollback(point, err)
		}
		if noNext != nil {
			gone := notUsable(point.ReplacedBy, noNext)
			return "", unfinishedRollback(point, says(
				fmt.Errorf("%w; %s cannot be restored either, because %w", err, point.ReplacedBy, gone),
				textNotUndone, apierr.Values{"version": point.ReplacedBy}))
		}
		log.ErrorContext(ctx, "rollback failed; restoring", "event", "update.revert_failed", "error", err)
		return "", u.goForward(ctx, log, point, next, err)
	}
	return point.Version, u.finishRevert(ctx, log, point)
}

// olderAgain puts the older data back for an older release that somebody has installed after
// the rollback was cut off with other data live. The service is stopped.
func (u *Updater) olderAgain(ctx context.Context, point RollbackPoint) error {
	dir := u.rollbackDir()
	if !u.mixed() {
		if err := u.shutOut(ctx, false); err != nil {
			return err
		}
		if err := u.keepSince(dir); err != nil {
			return errors.Join(err, u.giveMarkBack())
		}
	}
	return u.restoreState(ctx, filepath.Join(dir, stateName), point.ReplacedBy, point.Version, liveOlder,
		u.adapt(ctx, filepath.Join(dir, currentName)))
}

// finishRevert ends a rollback that worked: the release it replaced is held
// from automatic runs, and the point is used up.
func (u *Updater) finishRevert(ctx context.Context, log *slog.Logger, point RollbackPoint) error {
	if err := u.flushInstalled(); err != nil {
		return err
	}
	dir := u.rollbackDir()
	// The restored state may hold an older offer than the one being used.
	u.forgetRollbackPoint(ctx)
	u.step()
	u.tellUndone(ctx)
	_, err := u.held()
	u.asideUnusable(ctx, holdName, err)
	err = u.record(holdName, hold{Version: point.ReplacedBy})
	if err != nil {
		return err
	}
	u.step()
	// The point goes last: a later rollback would take a copy left here for its own.
	if _, moved := u.keepReplaced(ctx, log, dir, point.ReplacedBy, false); !moved {
		return errAsideFailed("rolled back to "+point.Version, dir)
	}
	err = u.dropPoint(ctx, log, dir, filepath.Join(dir, previousName), point.Version,
		filepath.Join(dir, previousName), filepath.Join(dir, nextName),
		filepath.Join(dir, stateName), filepath.Join(dir, stateName+begunSuffix),
		filepath.Join(dir, askedName), filepath.Join(dir, previousOnName), filepath.Join(dir, forwardName),
		filepath.Join(dir, forwardStateName), filepath.Join(dir, forwardStateName+begunSuffix))
	err = errors.Join(err, u.unmarkLive())
	log.InfoContext(ctx, "rolled back", "event", "update.reverted")
	return err
}

// dropPoint removes the copy of the service's environment, which the service has
// again, then the rollback point in dir, and then the rest: without the
// point nothing left behind can be mistaken for a rollback to run or finish. The
// package of running, in the folder kept, is saved first if a repair may need it.
func (u *Updater) dropPoint(ctx context.Context, log *slog.Logger, dir, kept, running string, rest ...string) error {
	if err := errors.Join(u.dropService(dir), u.forgetProgram()); err != nil {
		return err
	}
	used := filepath.Join(dir, usedName)
	if err := renameDurably(filepath.Join(dir, pointName), used); err != nil {
		return err
	}
	u.step()
	u.keepForRepair(ctx, log, kept, running)
	var problems []error
	for _, path := range rest {
		problems = append(problems, os.RemoveAll(path))
		u.step()
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}
	return os.RemoveAll(used)
}

// verifyKept verifies the kept artifact of version in dir again, offline, and
// returns its path.
func (u *Updater) verifyKept(dir, version string) (string, error) {
	asset, err := u.Method.Asset(version, u.GOARCH)
	if err != nil {
		return "", err
	}
	if err = u.Verifier.Verify("v"+version, dir, asset); err != nil {
		return "", fmt.Errorf("verify the kept %s: %w", asset, err)
	}
	return filepath.Join(dir, asset), nil
}

// restore puts a state copy back and installs version's artifact with apply.
// stateRestored reports whether the copy was put back. The service is stopped.
func (u *Updater) restore(
	ctx context.Context,
	apply func(context.Context, string) error,
	artifact, state, version string,
	adapt func(prepared string, again, whole bool) error,
) (stateRestored bool, err error) {
	if err = u.restoreState(ctx, state, strings.TrimPrefix(u.Running, "v"), version, liveOlder, adapt); err != nil {
		return false, fmt.Errorf("restore the state copy: %w", err)
	}
	return true, u.install(ctx, apply, artifact, version)
}

// restoreFailure is the error, and the log, for an attempt that failed and
// could not be undone. It names the state copy only while it still exists.
func restoreFailure(log *slog.Logger, attempt, back string, err, restoreErr error, stateRestored bool, state string) error {
	if stateRestored {
		log.ErrorContext(context.Background(), "restore failed after the state was restored",
			"event", "update.rollback_failed", "error", restoreErr)
		return says(fmt.Errorf("%s failed (%w), and %s was reinstalled on its restored state but could not be confirmed to run (%w)",
			attempt, err, back, restoreErr), textNotRunning, apierr.Values{"version": back})
	}
	log.ErrorContext(context.Background(), "restore failed",
		"event", "update.rollback_failed", "error", restoreErr, "state_copy", state)
	// What to do now comes first: the installer's output in err can be longer than a status.
	return says(says(fmt.Errorf("%s failed and so did restoring %s (%w); the state copy is kept at %s; %s failed with: %w",
		attempt, back, restoreErr, state, attempt, err),
		textNotUndone, apierr.Values{"version": back}), textDataKept, apierr.Values{"folder": state})
}

// readPrivate decodes name in dir, strictly, once dir is shown to be
// writable only by this process's user, or on Windows by administrators.
func readPrivate(dir, name string, trust securedir.Options, v any) error {
	root, err := openPrivateDir(dir, trust)
	if err != nil {
		return err
	}
	defer root.Close()
	return readMark(root, name, v)
}

// readMark is readIn for a file that has to be there.
func readMark(root *os.Root, name string, v any) error {
	found, err := readIn(root, name, v)
	if err == nil && !found {
		err = fmt.Errorf("%s: %w", filepath.Join(root.Name(), name), fs.ErrNotExist)
	}
	return err
}

// openPrivateDir opens dir, one of the verb's own directories, and judges what it
// opened: everything read through the handle is from the directory that passed.
func openPrivateDir(dir string, trust securedir.Options) (*os.Root, error) {
	root, err := opendir.Open(dir)
	if err != nil {
		return nil, err
	}
	if err = checkOpenedPrivateDir(root, dir, trust); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return root, nil
}

// writePrivate writes v to path, readable only by its owner.
func writePrivate(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, append(data, '\n'), 0o600)
}
