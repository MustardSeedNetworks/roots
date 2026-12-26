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
	"strconv"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/redact"
	"github.com/MustardSeedNetworks/roots/pkg/release"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// HealthTimeout bounds how long the new version has to come up healthy.
const HealthTimeout = 60 * time.Second

// StartLimit bounds how long it may take when it says that it is still starting,
// as with a long change to its database. A host that limits the update job itself
// has to allow twice as long: the release an undone update goes back to is waited
// for in the same way.
const StartLimit = 30 * time.Minute

var (
	// errStartLimit is a release that was still starting at StartLimit.
	errStartLimit = fmt.Errorf("it was not done with its start after %s", StartLimit)
	// errStartSilent is one that is still at a step and did not get on.
	errStartSilent = errors.New("it was starting and did not get on")
)

// startingLogEvery is how often the log says what a release that starts is doing.
const startingLogEvery = 10 * time.Second

const healthPoll = time.Second

// ErrNotNewer reports that the source offers nothing newer than the running
// version. Downgrades are refused: any older signed release verifies, so a
// source could otherwise roll a site back.
var ErrNotNewer = errors.New("no newer release is available")

// ErrRunActive reports that a run holds the run lock. An instrument never
// updates mid-run.
var ErrRunActive = errors.New("a run is active; update after it finishes")

// runActiveError is ErrRunActive for an install whose release is known.
type runActiveError struct{ version string }

func (e runActiveError) Error() string {
	return fmt.Sprintf("%v (%s is waiting)", ErrRunActive, e.version)
}
func (runActiveError) Unwrap() error { return ErrRunActive }

// ErrUpdateRunning is [ErrRunActive] when what holds the run lock is another
// update.
var ErrUpdateRunning error = updateRunningError{}

type updateRunningError struct{}

func (updateRunningError) Error() string { return "another update is running; wait for it to end" }
func (updateRunningError) Unwrap() error { return ErrRunActive }

// ErrRollbackRefused reports a rollback an administrator asked for that could not
// run at once. It never waits: it would run unattended later, and discard what
// was saved in the meantime. The request is gone, and they can ask again.
var ErrRollbackRefused = errors.New("nothing was rolled back")

// refusedError is an ErrRollbackRefused and what the attempt ran into.
type refusedError struct {
	why   string
	cause error
}

func (e refusedError) Error() string   { return ErrRollbackRefused.Error() + ": " + e.why }
func (e refusedError) Unwrap() []error { return []error{ErrRollbackRefused, e.cause} }

// rollbackPatience is longer than a trigger takes to start the verb.
const rollbackPatience = 5 * time.Minute

// ErrRolledBack reports an update that failed after the service stopped and
// was undone: the previous version and its state are back.
var ErrRolledBack = errors.New("the update was rolled back")

// ErrSuperseded reports an update or a rollback that was cut short and is over
// because a release was installed by hand since. That release stays, and runs.
var ErrSuperseded = errors.New("a release installed since stays")

// Fetcher downloads a release asset and every file that proves it, and
// returns its path only once it verified; Verify checks such a download again,
// offline. *release.Verifier is the real one.
type Fetcher interface {
	Fetch(ctx context.Context, src release.Source, tag, asset, dir string) (string, error)
	Verify(tag, dir, asset string) error
}

// Updater runs one in-place update.
type Updater struct {
	Product  Product
	Verifier Fetcher
	Source   release.Source
	Method   Method
	// DataDir is the daemon's state directory, which holds the run lock.
	DataDir string
	// DataDirTrust names any account beside the system's own that owns
	// DataDir's parent. Windows checks the staging directory and the rollback
	// point, which sit there, against it.
	DataDirTrust securedir.Options
	// ServiceDirs are the directories the product's Windows service verifies
	// with [securedir.Verify] when it starts, and empty means DataDir alone. An
	// update or a rollback that the service would not start after is refused
	// while the service still runs. That holds only if this is the same list,
	// the certificate directory included if the service verifies it, and if the
	// service verifies with the zero [securedir.Options] as LocalSystem: one
	// that trusts more accounts would be refused updates for their files.
	ServiceDirs []string
	// LockDir holds the service's instance lock.
	LockDir string
	// Running is the running version, with or without the leading v.
	Running string
	GOARCH  string
	// Health returns nil once the installed version reports version
	// (without the leading v) and is fully up.
	Health func(ctx context.Context, version string) error
	// HealthTimeout overrides the package default, for tests.
	HealthTimeout time.Duration
	Log           *slog.Logger
	// Redact removes the product's secrets from the lines of the service's log
	// that a failed update carries. Without one only the usual ones go.
	Redact *redact.Redactor
	// AfterRestore carries something from the newer state into an older one
	// that is about to go live, for what a whole kept file
	// ([Product.KeepOnRollback]) is too coarse for. It runs with the service
	// stopped, for a rollback and for the undoing of a failed update, and an
	// error fails that as a failed install does.
	//
	// prepared is the older state, in a directory only the verb can write:
	// nothing uses it until the hook has returned. newer is a data directory to
	// read and not to change, a database's write-ahead log included. It is
	// the live one when the newer state could not be kept, and empty when that is
	// of two versions as well. What the hook writes to prepared, a database's
	// journal included, has to fit in the 128 MB the updater holds for going back.
	//
	// After an attempt that was cut short the hook runs again on a fresh
	// prepared. If the live state is of one version it then runs twice: with
	// the state from before the first attempt, and with the live one, which the
	// service may have changed since. The second call must not undo what the
	// first one tightened.
	AfterRestore func(ctx context.Context, newer, prepared string) error
	// BeforeForward carries something from the older state into the newer one
	// that is about to go live again, because a rollback failed after the older
	// state had: what was changed while the older release was up. It runs with
	// the service stopped. An error is logged, and the newer state goes back
	// without the changes.
	//
	// older is the data directory of the older release, and restored the saved
	// copy the rollback put back, from before AfterRestore; both are to read and
	// not to change. prepared is a copy of the newer state, less the kept
	// entries, which nothing uses until the hook has returned. After an attempt
	// that was cut short the hook may run again, on a fresh prepared.
	BeforeForward func(ctx context.Context, older, restored, prepared string) error
	// place is where the update keeps its own files ([Updater.findPlace]).
	place string
	// request is an install asked for in this process. It is not saved: the
	// file would start the service's trigger, a second updater racing this one
	// for the run lock.
	request *Request
	// verifyDir replaces the check of ServiceDirs, for tests.
	verifyDir func(dir string) error
	// oneByOne makes a restore move entries where it could swap directories,
	// for tests.
	oneByOne bool
	// fault, for tests, makes keeping a copy at path fail.
	fault func(path string) error
	// copied, for tests, is called after each entry of the state's copy.
	copied func()
	// freeSpace replaces the question to the file system, for tests.
	freeSpace func(place string) (uint64, error)
	// noExchange makes the swap itself fail, once everything for it is ready, as
	// on a file system that has none. It is for tests.
	noExchange bool
	// told is the last step of a release that starts which is in the log. Only the
	// goroutine of Run uses it.
	told struct {
		version, step string
		at            time.Time
	}
	// stopped records that this run stopped the service, or that one that was
	// cut off may have.
	stopped bool
	// down says that somebody had stopped the service before this update or rollback,
	// or before the one that is being finished.
	down bool
	// to is the release this run is about to install, or to settle an update to.
	to string
	// noWayBack is why the update that this run installed or finished cannot be taken
	// back, or nil.
	noWayBack error
	// answered records that a release answered in this run.
	answered bool
	// unkept says that no copy of the data that is replaced could be made.
	unkept bool
	// settles says that this run ends an update that was cut off. Only the mark
	// ([unansweredName]) then tells whether the new release has answered.
	settles bool
	// served says that the release of this run had begun to serve before it was undone, and
	// copiedAt when the data to go back to were copied.
	served   bool
	copiedAt time.Time
	// unmarked says that there was no mark when the updater shut everybody out.
	unmarked bool
	// began is when this run did. It waits for a process started by hand no longer than
	// holderUntil, which is set when it first looks for one.
	began, holderUntil time.Time
	// onWait is called when such a wait begins.
	onWait func()
	// holderWait replaces the longest such wait, for tests.
	holderWait time.Duration
	// AfterStep is called after each change that putting a state back makes. It
	// is for tests, a product's too, which stop there as a power cut would.
	AfterStep func()
}

func (u *Updater) log() *slog.Logger {
	if u.Log != nil {
		return u.Log
	}
	return slog.Default()
}

// Run answers the waiting request, or the automatic install mode when none is
// waiting, and returns the version it installed. An install request, or an
// automatic run, updates to the newest release the source offers; on any
// failure after the service stopped, it restores the state copy and the
// previous version before returning the error. A rollback request restores
// the kept rollback point instead and makes no network request. An automatic
// run, or the request one left behind ([TriggerAutomatic]), that finds only
// the release an administrator rolled back, or one that is held since its update
// was undone, returns ErrHeld. While the service is stopped such a run returns
// [ErrServiceStopped].
//
// The version and hold checks come before the run lock, which only an install
// needs: a product with nothing to install reports ErrNotNewer or ErrHeld
// even while a run holds the lock (stem's reflector holds it for its whole
// life).
func (u *Updater) Run(ctx context.Context) (string, error) {
	u.to, u.noWayBack = "", nil
	installed, err := u.run(ctx)
	if err != nil && u.to != "" {
		err = &attemptError{error: err, to: u.to}
	}
	return installed, err
}

func (u *Updater) run(ctx context.Context) (string, error) {
	base := u.log()
	u.answered, u.settles, u.unkept, u.served, u.unmarked, u.copiedAt = false, false, false, false, false, time.Time{}
	u.began, u.holderUntil = time.Now(), time.Time{}
	if u.LockDir == "" {
		return "", errors.New("update: Updater.LockDir is missing")
	}
	if err := u.findPlace(); err != nil {
		return "", err
	}
	ended, err := u.holdRunning()
	switch {
	case errors.Is(err, ErrUpdateRunning):
		return "", u.refuseWaiting(err, "an update is running; ask again after it finishes")
	case err != nil:
		// Somebody else's under that name must not stop updates.
		base.WarnContext(ctx, "others cannot see that an update is running", "event", "update.running_unmarked", "error", err)
	default:
		defer ended()
		u.clearDisposable(context.WithoutCancel(ctx), func(ctx context.Context) error { return u.Method.Start(ctx) })
		u.dropStalePoint(context.WithoutCancel(ctx), func() (*Updater, error) { return u, nil })
	}
	var tgt target
	pending, waiting, peekErr := PendingRequest(u.DataDir)
	if u.request != nil {
		pending, waiting, peekErr = *u.request, true, nil
	}
	// An update or a rollback that was cut short can leave the state of two
	// versions mixed, or a release that does not start. Whatever was asked
	// for, it is finished first.
	unfinished := u.unfinished()
	// An unreadable request is left for TakeRequest under the lock, which
	// removes it and reports why.
	// What an update left in the data directory without its folder is cleared away under
	// the lock too, also if there is nothing newer.
	resolved := !unfinished && !u.mixed() && !updateFiles(u.DataDir) && peekErr == nil && (!waiting || pending.Action != ActionRollback)
	if resolved {
		var err error
		tgt, err = u.resolve(ctx)
		if err == nil && (!waiting || pending.Trigger == TriggerAutomatic) {
			err = u.checkAutomatic(ctx, tgt.to)
		}
		if err != nil {
			// This attempt answers the request, whatever its outcome.
			if u.request != nil {
				err = errors.Join(err, dropInstallRequest(u.DataDir))
			} else if waiting {
				err = errors.Join(err, dropRequest(u.DataDir, pending))
			}
			return "", err
		}
	}

	// A rollback that was cut short is finished instead, and may wait.
	asked := !unfinished && waiting && pending.Action == ActionRollback
	if asked && pending.rollbackExpired() {
		return "", u.refuseWaiting(ErrRollbackRefused,
			"the request is from "+pending.RequestedAt.Format(time.RFC3339)+"; ask again")
	}
	unlock, err := NewRunGuard(u.DataDir).Acquire()
	if errors.Is(err, ErrRunLockHeld) {
		if unfinished {
			return "", ErrRunActive
		}
		blocked := ErrRunActive
		if resolved {
			blocked = runActiveError{version: tgt.to}
		}
		return "", u.refuseWaiting(blocked, "a run is active; ask again after it finishes")
	}
	if err != nil {
		return "", err
	}
	defer unlock()
	if err = u.takeOldFolders(); err != nil {
		return "", err
	}
	work, cut, updateCut := u.cutShortUpdate()
	keeping, on, keepCut := u.keepCutShort()
	u.stopped = updateCut || u.revertCutShort()
	unfinished = u.stopped || keepCut
	if !unfinished && u.mixed() {
		// Its folder was not taken, or is gone. An update would copy the mixture.
		return "", u.mixedWithoutFolder()
	}
	if !updateCut {
		u.forgetPassed(ctx, strings.TrimPrefix(u.Running, "v"))
	}
	if !unfinished {
		// What an update left whose folder is gone. The service and commands go by it.
		if err = u.unmarkLive(); err != nil {
			return "", err
		}
	}
	defer u.loadAgain(ctx, base)
	// Under the run lock, the request is taken: this attempt answers it,
	// whatever its outcome, and a request made during a run waited for it.
	req, requested, err := TakeRequest(u.DataDir)
	if u.request != nil {
		// This install answers whatever else was waiting too.
		req, requested, err = *u.request, true, nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case updateCut:
		u.to = cut.To
		return u.resume(ctx, base, work, cut)
	case u.stopped:
		return u.revert(ctx, base, nil)
	case keepCut:
		u.to = on.To
		return u.finishKeeping(ctx, base, keeping, on)
	case requested && req.Action == ActionRollback:
		got, revertErr := u.revert(ctx, base, &req)
		if errors.Is(revertErr, ErrNoRollbackPoint) {
			u.forgetRollbackPoint(ctx)
		}
		return got, revertErr
	case asked && !requested:
		// Never install instead.
		return "", refusedError{why: "the request was withdrawn", cause: ErrRollbackRefused}
	}
	if !resolved {
		if tgt, err = u.resolve(ctx); err != nil {
			return "", err
		}
	}
	from, to := tgt.from, tgt.to
	if !requested || req.Trigger == TriggerAutomatic {
		if err = u.checkAutomatic(ctx, to); err != nil {
			return "", err
		}
	}
	log := base.With("from", from, "to", to, "method", u.Method.Name())
	log.InfoContext(ctx, "update started", "event", "update.started")

	if err = u.checkUndoneRoom(to); err == nil {
		err = u.checkRoom(updateCopies, undoReserve+wayBackRoom)
	}
	if err != nil {
		return "", err
	}
	// One that an earlier undoing left would be taken for this attempt's.
	if err = u.unmarkLive(); err != nil {
		return "", err
	}
	// Before the download, which an automatic update would repeat every day.
	if err = u.checkServiceDirs(ctx); err != nil {
		return "", err
	}
	if _, err = u.Method.Down(ctx); err != nil {
		return "", err
	}
	work, err = u.stagingDir(attempt{From: from, To: to})
	if err != nil {
		return "", err
	}
	artifacts, err := u.fetch(ctx, work, to, from)
	if err != nil {
		return "", errors.Join(err, removeDisposable(work, u.DataDirTrust))
	}
	next, previous := artifacts[0], artifacts[1]
	log.InfoContext(ctx, "update verified", "event", "update.verified")
	// While the service still runs: without the room, nothing has changed.
	size, err := stateSize(u.DataDir, u.Product.KeepOnRollback)
	var held uint64
	if err == nil {
		held, err = u.holdRoom(ctx, work, size)
	}
	if err != nil {
		return "", errors.Join(err, removeDisposable(work, u.DataDirTrust))
	}
	u.step()

	// Past this point an interrupt must not kill a package manager halfway
	// through: the update runs to success or rollback, bounded by the health
	// deadline. Only the wait for another copy of the product can still be interrupted.
	interruptible := ctx
	ctx = context.WithoutCancel(ctx)

	if u.down, err = u.Method.Down(ctx); err != nil {
		return "", errors.Join(err, removeDisposable(work, u.DataDirTrust))
	}
	a := attempt{From: from, To: to, Down: u.down, Restart: !u.down}
	if err = markDisposable(work, a); err != nil {
		return "", errors.Join(fmt.Errorf("record the update: %w", err), removeDisposable(work, u.DataDirTrust))
	}
	u.step()
	takeBack := u.begin(ctx, to)
	if err = u.stop(ctx); err != nil {
		takeBack()
		return "", errors.Join(fmt.Errorf("stop the service: %w", err), u.abandon(ctx, work))
	}
	waited := false
	// Nothing has begun during the wait, so a cut there must not count against the release.
	u.onWait = func() { takeBack(); waited = true }
	state := filepath.Join(work, stateName)
	err = u.copyAtRest(interruptible, state, func() {
		if waited {
			takeBack, waited = u.begin(ctx, to), false
		}
	})
	u.onWait = nil
	if err != nil {
		takeBack()
		return "", errors.Join(err, u.abandon(ctx, work))
	}
	log.InfoContext(ctx, "state copied", "event", "update.state_copied", "copy", state)
	if err = u.markAttempt(work, a); err == nil {
		err = u.saveService(work)
	}
	if err == nil {
		err = u.offerUndoRoom(work, to, held)
	}
	if err == nil {
		err = u.holdDataRoom(ctx)
	}
	if err == nil {
		err = u.writeMark(to)
	}
	if err != nil {
		takeBack()
		return "", errors.Join(fmt.Errorf("record the update: %w", err), u.abandon(ctx, work))
	}
	failed := u.markLog(ctx)
	if err = u.install(ctx, u.Method.Apply, next, to); err != nil {
		return "", u.undoFailed(ctx, log, work, previous, a, err, failed())
	}
	return to, u.installed(ctx, log, work, a)
}

// refuseWaiting returns cause. If a rollback waits, it drops that and says so.
func (u *Updater) refuseWaiting(cause error, why string) error {
	req, found, err := PendingRequest(u.DataDir)
	if err != nil || !found || req.Action != ActionRollback {
		return cause
	}
	return errors.Join(refusedError{why: why, cause: cause}, dropRequest(u.DataDir, req))
}

// installed ends an update that came up healthy.
func (u *Updater) installed(ctx context.Context, log *slog.Logger, work string, a attempt) error {
	if err := u.dropRoom(work); err != nil {
		return fmt.Errorf("%s is installed, but the room held to undo that could not be given back: %w", a.To, err)
	}
	if err := flushInstalled(u.DataDir, u.place); err != nil {
		return fmt.Errorf("%s is installed, but could not be written out: %w", a.To, err)
	}
	// While the attempt is open: the next run comes here again after a cut.
	if err := u.unmarkLive(); err != nil {
		log.WarnContext(ctx, "a later start may ask for the room to undo this update", "event", "update.room_not_dropped", "error", err)
	}
	u.step()
	if err := u.closeInstalled(work); err != nil {
		return fmt.Errorf("%s is installed, but the update could not be closed: %w", a.To, err)
	}
	log.InfoContext(ctx, "update installed", "event", "update.installed")
	u.keepRollbackPoint(ctx, log, work, a)
	return nil
}

// undoFailed puts back the state and the release from before an update that
// failed with cause.
func (u *Updater) undoFailed(
	ctx context.Context, log *slog.Logger, work, previous string, a attempt, cause error, written readLog,
) error {
	began := time.Now()
	cause = u.roomCause(work, a.To, cause)
	failed := cause
	notHeld := u.holdUndone(ctx, a.To, failed)
	cause = u.undoing(a.To, cause)
	log.ErrorContext(ctx, "update failed; rolling back, which can take several minutes",
		"event", "update.failed", "cause", causeOf(cause), "error", cause)
	if restored, err := u.undo(ctx, log, work, previous, a); err != nil {
		failure := restoreFailure(log, "the update to "+a.To, a.From, cause, err, restored, filepath.Join(work, stateName))
		switch {
		case !restored:
			return failure
		case u.unkept || len(copiesIn(work)) == 0:
			return fmt.Errorf("%w; no copy could be made of the data that was replaced", failure)
		default:
			return fmt.Errorf("%w; the data that was replaced is kept in %s", failure, work)
		}
	}
	if notHeld != nil { // the disk can have been full until now
		notHeld = u.holdUndone(ctx, a.To, failed)
	}
	if notHeld != nil {
		log.WarnContext(ctx, "an automatic run may try this release again", "event", "update.undone_not_held", "error", notHeld)
	}
	u.tellUndone(ctx)
	u.step()
	if err := flushInstalled(u.DataDir, u.place); err != nil {
		return fmt.Errorf("%s was restored, but could not be written out: %w", a.From, err)
	}
	if err := u.wentBackTo(a.From); err != nil {
		return errors.Join(fmt.Errorf("%w: update to %s failed and %s was restored: %w", ErrRolledBack, a.To, a.From, cause), err)
	}
	where, moved := u.keepReplaced(ctx, log, work, a.To)
	where += u.sinceServed(where)
	outcome := fmt.Errorf("%w: update to %s failed and %s was restored%s: %w", ErrRolledBack, a.To, a.From, where, cause)
	log.InfoContext(ctx, "rolled back", "event", "update.rolled_back",
		"cause", causeOf(cause), "took", time.Since(began).Round(time.Second))
	u.stopAgain(ctx, log)
	outcome = errors.Join(outcome, u.unmarkLive(), u.endWork(ctx, log, work, a.From, moved))
	u.keepLog(ctx, written)
	return outcome
}

// stop stops the service for the rest of the run.
func (u *Updater) stop(ctx context.Context) error {
	u.stopped = true
	return u.Method.Stop(ctx)
}

// checkAutomatic refuses an install that nobody asked for: one of a release that is
// held, and one that would start a service that somebody has stopped.
func (u *Updater) checkAutomatic(ctx context.Context, to string) error {
	if err := u.checkHold(ctx, to); err != nil {
		return err
	}
	return u.checkStopped(ctx)
}

func (u *Updater) checkStopped(ctx context.Context) error {
	down, err := u.Method.Down(ctx)
	switch {
	case down:
		return ErrServiceStopped
	case errors.Is(err, ErrServiceDisabled):
		return fmt.Errorf("%w: %w", ErrServiceStopped, err)
	default:
		return err
	}
}

// abandon ends an update that has changed nothing. Its folder stays until the service
// runs again, so that otherwise the next run starts it.
func (u *Updater) abandon(ctx context.Context, work string) error {
	unmarked := u.unmarkLive()
	if err := u.startAgain(ctx); err != nil {
		return errors.Join(fmt.Errorf("start the service: %w", err), unmarked)
	}
	return errors.Join(unmarked, removeDisposable(work, u.DataDirTrust))
}

// startAgain starts the service of a run that has changed nothing, unless it was
// stopped before.
func (u *Updater) startAgain(ctx context.Context) error {
	if u.down {
		return nil
	}
	return u.Method.Start(ctx)
}

// startNowOrLater is startAgain for a rollback, which has no folder of its own that
// makes the next run start the service.
func (u *Updater) startNowOrLater(ctx context.Context) error {
	err := u.startAgain(ctx)
	if err == nil {
		return nil
	}
	_, markErr := u.stagingDir(attempt{Restart: true})
	return errors.Join(fmt.Errorf("start the service: %w", err), markErr)
}

// stopAgain ends an undoing: a service that was down before stays down. The release
// that is back had to start to show that it runs.
func (u *Updater) stopAgain(ctx context.Context, log *slog.Logger) {
	if !u.down {
		return
	}
	if err := u.Method.Stop(ctx); err != nil {
		log.WarnContext(ctx, "the service was stopped before, and could not be stopped again",
			"event", "update.stop_failed", "error", err)
		return
	}
	log.InfoContext(ctx, "the service was stopped before, and is stopped again", "event", "update.stopped_again")
}

// loadAgain ends every run that stopped the service, or found it stopped by one
// that was cut off. Where stopping takes the service away from the service
// manager, a run that failed before it started one would leave it unknown there
// until the next boot. Starting it is what that boot would do.
func (u *Updater) loadAgain(ctx context.Context, log *slog.Logger) {
	method, ok := u.Method.(interface{ load(context.Context) error })
	if !ok || !u.stopped || u.down {
		return
	}
	if err := method.load(context.WithoutCancel(ctx)); err != nil {
		log.ErrorContext(ctx, "the service could not be loaded again", "event", "update.load_failed", "error", err)
	}
}

// undo puts back the state copy in work and the release a began from, after a failed
// update.
func (u *Updater) undo(ctx context.Context, log *slog.Logger, work, previous string, a attempt) (bool, error) {
	restored, reinstalled := filepath.Join(work, restoredName), filepath.Join(work, reinstalledName)
	if err := errors.Join(os.RemoveAll(restored), os.RemoveAll(reinstalled), syncDirs(work)); err != nil {
		return false, err
	}
	if err := u.stop(ctx); err != nil {
		return false, fmt.Errorf("stop the service: %w", err)
	}
	if err := u.waitForHolder(ctx, dataStays); err != nil {
		return false, err
	}
	if err := u.holdRoomAgain(ctx, log, work); err != nil {
		return false, err
	}
	if err := u.shutOut(ctx, false); err != nil {
		return false, err
	}
	if err := u.keepNewer(ctx, log, work, a.To); err != nil {
		return false, errors.Join(err, u.giveMarkBack())
	}
	current := filepath.Join(work, currentName)
	switch {
	case exists(current):
	case u.mixed():
		current = ""
	default:
		// It could not be kept, but nothing has replaced it yet. After a cut it may
		// be the older state, with what AfterRestore made of that.
		current = u.DataDir
	}
	return u.restore(ctx, func(ctx context.Context, artifact string) error {
		// The state went live just now. The mark must not reach the disk before it.
		if err := flushInstalled(u.DataDir, u.place); err != nil {
			return err
		}
		encoded, err := json.Marshal(restoredMark{Next: reinstalledName})
		if err != nil {
			return err
		}
		if err = atomicfile.WriteFile(restored, encoded, 0o600); err != nil {
			return err
		}
		u.step()
		return u.marked(log, reinstalled, u.Method.Reapply)(ctx, artifact)
	}, previous, filepath.Join(work, stateName), a.From, u.adapt(ctx, current))
}

// keepNewer copies the live data into work before undo replaces it. No copy, no
// undoing, with one exception: a new release that has never answered. Such a release
// can have saved something, and that is then lost, but nobody has worked with it, and
// a service that runs again matters more. The update run itself knows whether the
// release answered. A later one goes by the mark, which explains only a copy that had
// no room.
func (u *Updater) keepNewer(ctx context.Context, log *slog.Logger, work, to string) error {
	u.unkept = false
	// The release that was put on has to be the one installed: under the old one, put back
	// by hand, people may have worked since.
	unused := strings.TrimPrefix(u.Running, "v") == to && (u.markSays(undoingName, to) || u.markSays(unansweredName, to))
	if u.replacedIn(work) {
		if u.mixed() {
			return nil // nothing has run on it, and what was whole is kept
		}
		err := u.keepSince(work)
		if err == nil || !unused || u.answered || !diskFull(err) {
			return err
		}
		u.goBackWithoutCopy(ctx, log, err)
		return nil
	}
	// A copy left by an attempt that replaced nothing is out of date.
	if err := os.RemoveAll(filepath.Join(work, currentName)); err != nil {
		return err
	}
	err := u.keepCurrentState(work)
	if err == nil {
		return nil
	}
	if u.settles && (!unused || !diskFull(err)) || u.answered {
		return fmt.Errorf("the data is not replaced, because no copy of it could be made: %w", err)
	}
	u.goBackWithoutCopy(ctx, log, err)
	return nil
}

func (u *Updater) goBackWithoutCopy(ctx context.Context, log *slog.Logger, why error) {
	u.unkept = true
	log.ErrorContext(ctx, "the older data goes back without a copy of the current data; "+
		"what the new release saved since its start is lost",
		"event", "update.current_copy_failed", "error", why)
}

// fetch downloads and verifies the target release and the running one, and
// returns their artifacts in that order. The running version's artifact is
// the rollback: without it verified nothing is touched, so a rollback never
// needs the network.
func (u *Updater) fetch(ctx context.Context, work string, versions ...string) ([]string, error) {
	paths := make([]string, 0, len(versions))
	for _, v := range versions {
		asset, err := u.Method.Asset(v, u.GOARCH)
		if err != nil {
			return nil, err
		}
		dir := filepath.Join(work, v)
		if err = os.Mkdir(dir, 0o700); err != nil {
			return nil, err
		}
		path, err := u.Verifier.Fetch(ctx, u.Source, "v"+v, asset, dir)
		if err != nil {
			return nil, fmt.Errorf("verify %s: %w", asset, err)
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// install applies an artifact, starts the service and waits until version is
// healthy and the service manager has not restarted it.
func (u *Updater) install(
	ctx context.Context,
	apply func(context.Context, string) error,
	artifact, version string,
) error {
	if err := apply(ctx, artifact); err != nil {
		return fmt.Errorf("install: %w", err)
	}
	return u.startHealthy(ctx, version, time.Now().Add(StartLimit))
}

// tellStarting logs what a release that starts is doing. A step that comes too
// soon after the last one is logged with now, before the release is given up.
func (u *Updater) tellStarting(ctx context.Context, version string, doing instance.Starting, now bool) {
	step := doing.String()
	if doing.Step == "" || u.told.version == version && (u.told.step == step || !now && time.Since(u.told.at) < startingLogEvery) {
		return
	}
	u.told.version, u.told.step, u.told.at = version, step, time.Now()
	u.log().InfoContext(ctx, "the release is still starting; waiting for it", "event", "update.starting",
		"version", version, "step", step)
}

// waitHealthy waits until version is healthy, and not beyond limit. A service that
// is silent for the health timeout has failed. One that says it is still starting
// is waited for as long as it gets on and has not been started again.
func (u *Updater) waitHealthy(ctx context.Context, version string, restarts int, limit time.Time) (err error) {
	timeout := cmp.Or(u.HealthTimeout, HealthTimeout)
	deadline := time.Now().Add(timeout)
	var last instance.Starting
	var answer error
	defer func() {
		if err != nil {
			u.tellStarting(ctx, version, last, true)
		}
	}()
	for {
		askCtx, cancel := context.WithDeadline(ctx, deadline)
		asked := u.Health(askCtx, version)
		cutOff := askCtx.Err() != nil
		cancel()
		if asked == nil {
			return nil
		}
		// The end of the time cuts the last question off, which says nothing about
		// the service. What it said before that does.
		if answer == nil || !cutOff {
			answer = asked
		}
		if _, refused := u.refusal(version); refused {
			return fmt.Errorf("health check: %s does not change the data: %w", version, answer)
		}
		starting, isStarting := errors.AsType[*StartingError](answer)
		if isStarting && starting.Starting != last {
			last = starting.Starting
			deadline = time.Now().Add(timeout)
			if now, countErr := u.Method.Restarts(ctx); countErr == nil && now != restarts {
				return fmt.Errorf("health check: %s stopped while it was starting (%s)", version, last)
			}
		}
		if isStarting {
			u.tellStarting(ctx, version, last, false)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("health check: %w: %w", ctx.Err(), answer)
		case <-time.After(min(healthPoll, time.Until(deadline), time.Until(limit))):
		}
		switch now := time.Now(); {
		case !now.Before(limit):
			return fmt.Errorf("health check of %s: %w: %w", version, errStartLimit, answer)
		case !now.Before(deadline) && isStarting:
			return fmt.Errorf("health check: %s could not be confirmed to run: %w for %s (%s): %w",
				version, errStartSilent, timeout, last, answer)
		case !now.Before(deadline):
			return fmt.Errorf("health check: %s could not be confirmed to run within %s: %w", version, timeout, answer)
		}
	}
}

// startHealthy starts the service, which may be running already, and waits until
// version is healthy, but not beyond limit, and the service manager has not
// restarted it.
func (u *Updater) startHealthy(ctx context.Context, version string, limit time.Time) error {
	if err := u.Method.Start(ctx); err != nil {
		return fmt.Errorf("start the service: %w", err)
	}
	restarts, err := u.Method.Restarts(ctx)
	if err != nil {
		return fmt.Errorf("read the service restart count: %w", err)
	}
	if err = u.waitHealthy(ctx, version, restarts, limit); err != nil {
		return err
	}
	u.answered = true
	after, err := u.Method.Restarts(ctx)
	if err != nil {
		return fmt.Errorf("read the service restart count: %w", err)
	}
	if after != restarts {
		return fmt.Errorf("health check: the service restarted %d times after %s started", after-restarts, version)
	}
	return nil
}

// parseVersion reads MAJOR.MINOR.PATCH; release tags carry nothing else.
func parseVersion(v string) ([3]int, bool) {
	var parts [3]int
	fields := strings.Split(v, ".")
	if len(fields) != len(parts) {
		return parts, false
	}
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || n < 0 {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}

// Newer reports whether candidate is a release newer than running. Either
// may carry a leading v; anything that is not MAJOR.MINOR.PATCH is never
// newer.
func Newer(candidate, running string) bool {
	c, okC := parseVersion(strings.TrimPrefix(candidate, "v"))
	r, okR := parseVersion(strings.TrimPrefix(running, "v"))
	return okC && okR && isNewer(c, r)
}

func isNewer(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

// target is the running version and the newer release an install moves to,
// both without the leading v.
type target struct{ from, to string }

// resolve finds the release an install would move to, or ErrNotNewer when the
// source offers nothing newer than the running version.
func (u *Updater) resolve(ctx context.Context) (target, error) {
	from := strings.TrimPrefix(u.Running, "v")
	fromParts, ok := parseVersion(from)
	if !ok {
		return target{}, fmt.Errorf(
			"%w: the running version %q is not a release, so there is nothing to roll back to",
			ErrUnsupportedInstall,
			u.Running,
		)
	}
	latest, err := u.Source.Latest(ctx)
	if err != nil {
		return target{}, fmt.Errorf("find the latest release: %w", err)
	}
	to := strings.TrimPrefix(latest, "v")
	if toParts, valid := parseVersion(to); !valid || !isNewer(toParts, fromParts) {
		return target{}, fmt.Errorf("%w: the source's latest is %s and this is %s", ErrNotNewer, latest, from)
	}
	u.to = to
	return target{from: from, to: to}, nil
}
