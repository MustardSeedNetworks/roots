// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
	"github.com/MustardSeedNetworks/roots/pkg/release"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// ErrNotPrivileged is the update verb run without root or an elevated token.
// Each product maps it to its own exit code.
var ErrNotPrivileged = errors.New(
	"run this as root (in PowerShell as administrator on Windows): " +
		"an update replaces the installed package and restarts the service")

// Args are the update verb's flags: --mode, --source and --scheduled. Set
// reports a flag given on the command line, so an empty value is still
// checked.
type Args struct {
	Mode      Mode
	ModeSet   bool
	Source    string
	SourceSet bool
	Scheduled bool
	// Settle finishes an update or a rollback that was cut off, and does
	// nothing else: it installs no release that was not under way and never
	// uses the network. A request that waited for the package manager it only
	// writes again, which starts the updater for it. It is for a trigger that runs
	// after every boot and every few minutes from then on: with nothing to do it
	// only reads, and says nothing.
	Settle bool
	// Unfinished only asks: Run returns [ErrUnfinished] when an update or a
	// rollback was cut off and has to be finished, or is running, nil when none
	// was, and [ErrCannotTell] when it cannot tell, or not within half a minute.
	// It changes nothing, keeps no lock and uses no network. It is for a package
	// script, before it removes the product for good: the package scripts also run
	// while an update is under way, which looks unfinished too.
	Unfinished bool
}

// The exit statuses for [ErrUnfinished] and [ErrCannotTell] in answer to
// [Args.Unfinished], the same in every product. A package script removes nothing
// on either.
const (
	ExitUnfinished = 3
	ExitCannotTell = 4
)

// Messages are the product's own words in the verb's output.
type Messages struct {
	// RunActive answers a manual install while a run holds the run lock: what
	// the run is and how to stop it.
	RunActive string
	// ReplaceSettings says how to replace an update settings file the verb
	// cannot use.
	ReplaceSettings string
	// Describe is the line printed once a mode is saved.
	Describe func(Settings) string
}

// CLI is one product's update verb. The product parses its flags into Args,
// supplies where its data lives and how its health is read, and maps
// [ErrNotPrivileged] to its exit code; everything else is shared.
type CLI struct {
	Product Product
	// Running is this binary's version.
	Running string
	// DataDir is the service's state directory, an absolute path.
	DataDir string
	// DataDirTrust names the service account that owns DataDir's parent, so a
	// missing DataDir can be created under it. A directory that exists is
	// never re-permissioned.
	DataDirTrust securedir.Options
	// ServiceDirs are all the directories the product's Windows service verifies
	// when it starts. Every product with one sets it; see [Updater.ServiceDirs]
	// for what has to match.
	ServiceDirs []string
	// LockDir is [Updater.LockDir].
	LockDir string
	// Blocked, when it is set, is why the product cannot tell where its service
	// keeps its data, such as settings that cannot be read. Nothing runs then: the
	// reason is the answer, and also the saved outcome of an install, in DataDir as
	// far as that is known.
	Blocked error
	// SetupComplete reports the install claimed. It is read on every call, so
	// a claim the service makes after the verb starts opens the update gate.
	SetupComplete func() (bool, error)
	// DaemonHealth asks the restarted service for its build; [CheckBuild]
	// judges the answer. A Windows install with no service runs the installed
	// binary's `version --json` instead.
	DaemonHealth func(ctx context.Context, want string) error
	Log          *slog.Logger
	// Redact is [Updater.Redact].
	Redact   *redact.Redactor
	Out      io.Writer
	Messages Messages
	// Extend adds the product's own work to an update, such as a second package
	// that follows the binary's: it wraps the Verifier and Method of the
	// Updater built for this run. What it returns is called when the run ends
	// and reports what the addition could not do. That never fails the update;
	// it is logged and saved as the outcome's detail. A Method that puts more on than the
	// binary's package is an [OwnPart] as well.
	Extend func(ctx context.Context, u *Updater) func() error

	// installing is that an installer was at work when this run began.
	installing bool
	// link is [Updater.link].
	link string
	// privileged replaces [Privileged] in tests.
	privileged func() bool
	// startUpdater replaces [Starter.Start] in tests.
	startUpdater func(ctx context.Context) error
	// updater replaces newUpdater in tests, where no package owns the binary.
	updater func(ctx context.Context, source string) (*Updater, error)
}

// Run checks the flags, then the privilege, creates a missing data directory,
// and then saves the mode (--mode), runs what the update timer runs
// (--scheduled), or installs the newest release now. A manual install is an
// administrator's Install: it overrides a rollback hold, and says so.
func (c CLI) Run(ctx context.Context, args Args) error {
	if err := c.validate(args); err != nil {
		return err
	}
	privileged := Privileged
	if c.privileged != nil {
		privileged = c.privileged
	}
	if !privileged() {
		return ErrNotPrivileged
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	exe, exeErr := thisBinary()
	installed, aside := "", false
	if exeErr == nil && runtime.GOOS == "windows" {
		installed, aside = movedFrom(exe)
	}
	if args.Settle && sinceBoot() < afterBoot {
		return nil
	}
	if !args.Unfinished && !args.ModeSet {
		busy := c.askInstaller(ctx, args)
		c.installing = busy != nil
		if over, err := c.waitsForInstaller(ctx, args, aside, busy); over {
			return err
		}
	}
	if args.Settle && !aside && c.nothingToSettle(ctx) {
		return nil
	}
	if c.Blocked != nil {
		return c.blocked(ctx, args)
	}
	if args.Unfinished {
		return inTime(ctx, c.sayWhatIsUnfinished)
	}
	// Before anything is written to a folder that the unfinished update is not of.
	if _, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust); errors.Is(err, errOtherFolder) {
		return err
	}
	folder, err := RealDataDir(c.DataDir)
	if err != nil {
		return c.withAdvice(err)
	}
	if c.LockDir == c.DataDir {
		c.LockDir = folder
	}
	if folder != c.DataDir {
		c.link = c.DataDir
	}
	c.DataDir = folder
	if err = c.ensureDataDir(); err != nil {
		return err
	}
	if aside {
		return c.putBack(ctx, installed, args)
	}
	if exeErr == nil && runtime.GOOS == "windows" && !c.installing {
		c.tidyPrograms(exe)
	}
	if args.ModeSet {
		return c.configure(args)
	}
	if !c.installing {
		defer c.oneEntry(ctx)
	}
	switch {
	case args.Settle:
		return c.settleOnly(ctx)
	case args.Scheduled:
		return c.scheduled(ctx)
	default:
		return c.manual(ctx, args)
	}
}

func (c CLI) blocked(ctx context.Context, args Args) error {
	if args.Unfinished {
		return fmt.Errorf("%w: %w", ErrCannotTell, c.Blocked)
	}
	c.Log.ErrorContext(ctx, "the update command cannot tell where the service keeps its data",
		"event", "update.blocked", "error", c.Blocked)
	if args.ModeSet {
		return c.Blocked
	}
	if err := c.saveBlocked(); err != nil {
		c.Log.WarnContext(ctx, "could not record the update outcome", "event", "update.status_failed", "error", err)
	}
	return c.Blocked
}

// saveBlocked leaves the status of an update that is under way, or was cut off, and
// keeps what an earlier one says about a cut that nothing can finish.
func (c CLI) saveBlocked() error {
	if u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust); err == nil {
		ended, lockErr := u.holdRunning()
		if errors.Is(lockErr, ErrUpdateRunning) {
			return nil
		}
		if lockErr == nil {
			defer ended()
		}
	}
	last, _, err := LoadStatus(c.DataDir)
	if err != nil || last.Outcome == OutcomeUnsettled {
		return err
	}
	st := StatusFor(time.Now(), c.Running, "", c.Blocked)
	if _, note, noted := strings.Cut(last.Error, leftoverNote); noted {
		st = st.withLeftover(&sayingError{
			error: errors.New(leftoverNote + note), texts: last.leftoverTexts(),
		})
	}
	return SaveStatus(c.DataDir, st)
}

// validate checks the flags without touching the system.
func (c CLI) validate(args Args) error {
	if args.Unfinished && (args.Settle || args.Scheduled || args.ModeSet || args.SourceSet) {
		return errors.New("--unfinished takes no other flag")
	}
	if args.Settle && (args.Scheduled || args.ModeSet || args.SourceSet) {
		return errors.New("--settle takes no other flag")
	}
	if args.Scheduled && (args.ModeSet || args.SourceSet) {
		return errors.New("--scheduled takes no other flag: it installs from the saved source")
	}
	if args.ModeSet {
		if err := (Settings{Mode: args.Mode}).Validate(); err != nil {
			return fmt.Errorf("--mode: %w", err)
		}
	}
	if args.SourceSet {
		if _, err := release.ParseSource(args.Source, c.Product.Repository, http.DefaultClient); err != nil {
			return fmt.Errorf("--source: %w", err)
		}
	}
	return nil
}

// ensureDataDir creates a data directory the service has not created yet, as
// an install script can run the verb before the first start, and gives it the
// owner of its parent so the service can still write it.
func (c CLI) ensureDataDir() error {
	if _, err := os.Lstat(c.DataDir); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	dir, err := securedir.Canonical(c.DataDir, c.DataDirTrust)
	if err != nil {
		return fmt.Errorf("create the data directory %s: %w", c.DataDir, err)
	}
	if err = securedir.Ensure(dir, c.DataDirTrust); err != nil {
		return fmt.Errorf("create the data directory %s: %w", c.DataDir, err)
	}
	return ShareWithDataDir(dir, filepath.Dir(dir))
}

// settings reads the update choice, saying how to replace a file that cannot
// be used.
func (c CLI) settings() (Settings, error) {
	settings, err := LoadSettings(c.DataDir)
	if err != nil {
		return Settings{}, c.unusable(err)
	}
	return settings, nil
}

func (c CLI) unusable(err error) error {
	return fmt.Errorf("%w\nTo replace it, %s", err, c.Messages.ReplaceSettings)
}

// configure saves the mode and, when given, the source. A settings file that
// does not load is replaced: this is how an administrator repairs one.
func (c CLI) configure(args Args) error {
	settings, err := LoadSettings(c.DataDir)
	if err != nil {
		c.Log.Warn("replacing update settings that could not be read",
			"event", "update.settings_replaced", "error", err)
		settings = DefaultSettings()
	}
	previous := settings.Mode
	settings.Mode = args.Mode
	if args.SourceSet {
		settings.Source = args.Source
	}
	if err = SaveSettings(c.DataDir, settings); err != nil {
		return err
	}
	c.Log.Info("update settings changed", "event", "update.settings_changed", "user", "cli",
		"mode", string(settings.Mode), "previous_mode", string(previous), "source", settings.ShownSource())
	_, err = fmt.Fprintln(c.Out, c.Messages.Describe(settings))
	return err
}

// scheduled is what the update timer and the Install trigger run. It decides
// from the data directory alone, before any network call, whether anything is
// due. An administrator's request to install made during a run is left in place, also
// before any network call, and the service raises it again when the run ends.
// An automatic install looks up the release first, and only one that has a
// release to install is kept the same way ([CLI.keepAutomatic]), so it does
// not wait a day for the next timer. What it finds is an error if someone has to
// act: a failed install, a rollback refused for more than an active run, or an earlier
// update that was cut off and cannot be read.
func (c CLI) scheduled(ctx context.Context) error {
	if c.unfinished() || c.downWithoutRecord(ctx) {
		return c.waited(ctx, c.settle(ctx))
	}
	if err := c.dropOverdue(ctx, true); err != nil {
		return err
	}
	trigger, settings, dropped, err := Due(c.DataDir, c.SetupComplete)
	if dropped {
		c.Log.InfoContext(ctx, "an install request was dropped: updates are off, "+
			"setup is not complete, or automatic updates were turned off while it waited",
			"event", "update.skipped", "reason", "request_dropped")
	}
	if err != nil {
		if _, loadErr := LoadSettings(c.DataDir); loadErr != nil {
			return c.unusable(loadErr)
		}
		return err
	}
	if trigger == TriggerNone {
		c.Log.InfoContext(ctx, "no update is due", "event", "update.skipped", "reason", "not_due")
		c.clearDisposable(ctx)
		return c.reportDamaged(ctx)
	}
	if trigger == TriggerRequest {
		active, lockErr := runLockHeld(c.DataDir)
		if lockErr != nil {
			return lockErr
		}
		if active {
			c.Log.InfoContext(ctx, "a run is active; the update waits for it to end",
				"event", "update.skipped", "reason", "run_active")
			return SaveStatus(c.DataDir, StatusFor(time.Now(), c.Running, "", ErrRunActive))
		}
	}
	c.Log.InfoContext(ctx, "update due", "event", "update.due", "trigger", string(trigger))
	installed, err := c.install(ctx, settings.SourceSpec(), nil)
	switch {
	case errors.Is(err, ErrNotNewer):
		return errors.Join(c.upToDate(err), c.reportDamaged(ctx))
	case errors.Is(err, ErrHeld):
		c.Log.WarnContext(ctx, "the newest release was not installed", "event", "update.skipped", "reason", "held", "error", err)
		return c.reportDamaged(ctx)
	case errors.Is(err, ErrServiceStopped):
		c.Log.InfoContext(ctx, "no update was installed: the service is stopped or disabled",
			"event", "update.skipped", "reason", "service_stopped", "detail", err)
		return c.reportDamaged(ctx)
	case errors.Is(err, ErrRollbackRefused): // logged and recorded by install
		if errors.Is(err, ErrRunActive) || errors.Is(err, errPackagesBusy) {
			return nil // nothing is broken, and they can ask again
		}
		return err
	case errors.Is(err, ErrRunActive):
		c.Log.InfoContext(ctx, "a run is active; the update waits for it to end",
			"event", "update.skipped", "reason", "run_active")
		if trigger == TriggerAutomatic {
			return c.keepAutomatic(err)
		}
		return nil
	case errors.Is(err, errNotBegun):
		c.Log.InfoContext(ctx, "no update was begun, because another program is changing packages",
			"event", "update.skipped", "reason", "packages_busy", "detail", err)
		return nil
	case err != nil:
		return err
	}
	_, err = fmt.Fprintln(c.Out, outcomeLine(c.Running, installed, ""))
	return err
}

func (c CLI) unfinished() bool {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	return err == nil && u.unfinished()
}

// downWithoutRecord reports a service that has to be started for want of a record.
func (c CLI) downWithoutRecord(ctx context.Context) bool {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return false
	}
	u.Health = c.DaemonHealth
	return len(u.downWithoutRecord(ctx)) > 0
}

func (c CLI) sayUnfinished() error {
	_, err := fmt.Fprintln(c.Out, "An earlier update was cut short. Finishing it first.")
	return err
}

// settleOnly is the run after a boot. It succeeds when the host is on one whole
// release at the end, the older one included: the service manager should show a
// failure only when someone has to act. An update that had to be undone is in the
// log and in the status.
func (c CLI) settleOnly(ctx context.Context) error {
	if !c.unfinished() && !c.downWithoutRecord(ctx) {
		c.settleLeftUpgrade(ctx)
		if err := errors.Join(c.dropOverdue(ctx, false), c.raiseWaiting(ctx)); err != nil {
			return err
		}
		if err := c.startLeftStopped(ctx); err != nil {
			return err
		}
		c.clearDisposable(ctx)
		return c.reportDamaged(ctx)
	}
	// The one that is under way looks unfinished too, and it holds the lock.
	if active, err := runLockHeld(c.DataDir); err != nil || active {
		return err
	}
	err := c.settle(ctx)
	if errors.Is(err, errPackagesBusy) && c.unfinished() {
		c.notCounted(ctx)
	}
	err = c.waited(ctx, err)
	if err != nil && c.unfinished() {
		c.tellNextTry(ctx)
	}
	if err == nil || c.unfinished() || errors.Is(err, errRecordLost) {
		return err
	}
	c.Log.WarnContext(ctx, "an update that was cut off is undone", "event", "update.settled", "outcome", err)
	_, printErr := fmt.Fprintln(c.Out, err)
	return printErr
}

// settleLeftUpgrade does nothing while another run is under way, like clearDisposable.
func (c CLI) settleLeftUpgrade(ctx context.Context) {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return
	}
	u.LockDir = c.LockDir
	ended, err := u.holdRunning()
	if err != nil {
		return
	}
	defer ended()
	var said strings.Builder
	err = settleLeftUpgrade(c.Product.WindowsService, &said)
	if err != nil {
		c.Log.WarnContext(ctx, "an upgrade was cut off, and how the service was set before could not be put back",
			"event", "update.upgrade_not_settled", "error", err)
	} else if said.Len() > 0 {
		c.Log.InfoContext(ctx, "an upgrade was cut off; the service is set as it was before",
			"event", "update.upgrade_settled", "detail", strings.TrimSpace(said.String()))
	}
}

// clearDisposable is [Updater.clearDisposable] for a run that installs nothing. It
// does nothing while another run or an installer is under way.
func (c CLI) clearDisposable(ctx context.Context) {
	if c.installing {
		return
	}
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return
	}
	u.Log, u.LockDir = c.Log, c.LockDir
	if ended, lockErr := u.holdRunning(); lockErr == nil {
		defer ended()
		u.clearDisposable(context.WithoutCancel(ctx), func(ctx context.Context) error {
			whole, buildErr := c.build(ctx, DefaultSource)
			if buildErr != nil {
				return buildErr
			}
			return whole.startStopped(ctx)
		})
		u.dropStalePoint(context.WithoutCancel(ctx), func() (*Updater, error) { return c.build(ctx, DefaultSource) })
	}
}

// reportDamaged fails if an earlier run was cut off and what it left cannot be read,
// so that nothing finishes it. The status says so until someone has dealt with it.
// A run that is under way writes the status itself, and its folders are its own, so
// nothing is said while one lives. The system lets go of the lock of one that died.
// The lock's file stays, like after every run: removing it would let two runs in.
func (c CLI) reportDamaged(ctx context.Context) error {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return err
	}
	u.Log = c.Log
	if last, _, loadErr := LoadStatus(c.DataDir); loadErr == nil &&
		!strings.Contains(last.Error, leftoverNote) && !strings.HasPrefix(last.Error, errRecordLost.Error()) {
		if _, cause := u.damaged(); cause == nil {
			return nil
		}
	}
	ended, err := u.holdRunning()
	if errors.Is(err, ErrUpdateRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer ended()
	reason := u.leftover(ctx)
	last, found, err := LoadStatus(c.DataDir)
	if err != nil {
		return errors.Join(reason, err)
	}
	st := last.withLeftover(reason)
	if reflect.DeepEqual(st, last) {
		return reason
	}
	if reflect.DeepEqual(st, Status{}) {
		return removeStatus(c.DataDir)
	}
	if !found {
		st.At, st.Outcome, st.From = time.Now().UTC(), OutcomeFailed, c.Running
	}
	return errors.Join(reason, SaveStatus(c.DataDir, st))
}

// noteLeftover is st with what an earlier run left and nobody can read, if there is
// anything: a newer release installs over it, and it is there whatever came of that.
// If another run has started since, the next scheduled one adds it.
func (c CLI) noteLeftover(ctx context.Context, st Status) Status {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return st
	}
	u.Log = c.Log
	ended, err := u.holdRunning()
	if err != nil {
		return st
	}
	defer ended()
	return st.withLeftover(u.leftover(ctx))
}

// settle finishes an update or a rollback that was cut short, whatever the
// mode says: the service may not start until it has. It needs no network.
func (c CLI) settle(ctx context.Context) error {
	if err := c.sayUnfinished(); err != nil {
		return err
	}
	installed, err := c.install(ctx, DefaultSource, nil)
	switch {
	case errors.Is(err, ErrRunActive):
		c.Log.InfoContext(ctx, "a run is active; the update that was cut short waits for it to end",
			"event", "update.skipped", "reason", "run_active")
		return nil
	case errors.Is(err, ErrSuperseded):
		// Nothing is left to do, and the release that is installed runs.
		_, err = fmt.Fprintln(c.Out, err)
		return err
	case err != nil:
		return err
	}
	_, err = fmt.Fprintln(c.Out, outcomeLine(c.Running, installed, ""))
	return err
}

// keepAutomatic turns an automatic install that a run blocked into a request
// naming the release it waits to install, which the service raises again when
// the run's last hold is released. It stays an automatic install: the hold and
// the mode are checked again when it is taken. It never replaces a request an
// administrator made meanwhile, and it leaves a kept one that already names
// the release alone, because writing the file starts the verb again.
func (c CLI) keepAutomatic(blocked error) error {
	active, ok := errors.AsType[runActiveError](blocked)
	if !ok {
		return nil // an update that was cut short waits as it is
	}
	pending, found, err := PendingRequest(c.DataDir)
	if err != nil {
		return err
	}
	if found && (pending.Trigger != TriggerAutomatic || pending.Version == active.version) {
		return nil
	}
	return SaveRequest(c.DataDir, Request{
		Action:      ActionInstall,
		Trigger:     TriggerAutomatic,
		RequestedAt: time.Now().UTC(),
		By:          c.Product.Name + " (scheduled)",
		Version:     active.version,
	})
}

// manual installs the newest release now, from --source or the saved source.
// The saved settings gate every callout, so a file that cannot be used stops
// it here with the way to fix it.
func (c CLI) manual(ctx context.Context, args Args) error {
	settings, err := c.settings()
	if err != nil && c.unfinished() {
		return errors.Join(c.settle(ctx), err) // that needs no settings, and the service may be stopped
	}
	if err != nil {
		return err
	}
	source := settings.SourceSpec()
	if args.SourceSet {
		source = args.Source
	}
	held := ""
	if u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust); err == nil {
		held, _ = u.held() // one that cannot be read names no release
	}
	if c.unfinished() {
		if err = c.sayUnfinished(); err != nil {
			return err
		}
	}
	req := Request{Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: time.Now().UTC(), By: "cli"}
	installed, err := c.install(ctx, source, &req)
	switch {
	case errors.Is(err, ErrNotNewer):
		return errors.Join(c.upToDate(err), c.reportDamaged(ctx))
	case errors.Is(err, ErrUpdateRunning):
		return ErrUpdateRunning
	case errors.Is(err, ErrRunActive):
		return manualBlockedError{message: c.Messages.RunActive}
	case errors.Is(err, ErrSuperseded):
		_, err = fmt.Fprintln(c.Out, err)
		return err
	case err != nil:
		return err
	}
	_, err = fmt.Fprintln(c.Out, outcomeLine(c.Running, installed, held))
	return err
}

func (c CLI) upToDate(err error) error {
	_, err = fmt.Fprintf(c.Out, "Already up to date: %v\n", err)
	return err
}

// manualBlockedError is a manual install refused by a run, in the product's
// words.
type manualBlockedError struct{ message string }

func (e manualBlockedError) Error() string { return e.message }
func (manualBlockedError) Unwrap() error   { return ErrRunActive }

// outcomeLine is the line an install prints. held is the release an earlier
// rollback held back, which an administrator's install overrides.
func outcomeLine(running, installed, held string) string {
	switch {
	case Newer(running, installed):
		return fmt.Sprintf("Rolled back to %s.", installed)
	case held != "" && held == installed:
		return fmt.Sprintf("Updated to %s, overriding the rollback hold on it.", installed)
	default:
		return fmt.Sprintf("Updated to %s.", installed)
	}
}

// install runs one verified in-place update from source, records its outcome
// for the Settings notice, and logs it. req is an install asked for on this
// command line; without one the updater answers the saved request.
func (c CLI) install(ctx context.Context, source string, req *Request) (string, error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	installed, extensionErr, err := c.runUpdater(ctx, source, req)
	if errors.Is(err, ErrRollbackRefused) {
		c.Log.WarnContext(ctx, "a rollback was refused, and does not wait",
			"event", "update.rollback_refused", "reason", err)
	}
	if errors.Is(err, ErrUpdateRunning) {
		last, _, loadErr := LoadStatus(c.DataDir)
		if !errors.Is(err, ErrRollbackRefused) || loadErr != nil || last.Outcome == OutcomeUnsettled {
			return "", err // the status is that update's to write
		}
	}
	if errors.Is(err, ErrServiceStopped) && extensionErr == nil {
		return "", err // nothing was tried
	}
	if extensionErr != nil {
		c.Log.ErrorContext(ctx, "part of the update was not done", "event", "update.extension_failed", "error", extensionErr)
	}
	if errors.Is(err, errNotBegun) && req != nil {
		return "", err // whoever ran the command reads it, and it is not tried again
	}
	if errors.Is(err, errPackagesBusy) && c.unfinished() {
		return "", err // the status that it is not finished stays true, and says why
	}
	status := StatusFor(time.Now(), c.Running, installed, err)
	if extensionErr != nil {
		all := errors.Join(err, extensionErr)
		status.Error = all.Error()
		status = status.withCodes(all)
	}
	if saveErr := saveOutcome(c.DataDir, c.noteLeftover(ctx, status)); saveErr != nil {
		c.Log.WarnContext(ctx, "could not record the update outcome", "event", "update.status_failed", "error", saveErr)
	}
	switch {
	case err != nil:
	case Newer(c.Running, installed):
		c.Log.InfoContext(ctx, c.Product.Name+" rolled back", "event", "update.reverted", "to", installed, "user", "cli")
	default:
		c.Log.InfoContext(ctx, c.Product.Name+" updated", "event", "update.installed", "to", installed, "user", "cli")
	}
	return installed, err
}

// runUpdater runs the updater, which takes the request once it holds the run
// lock. A failure before that point takes the request too, so a request still
// causes at most one attempt. extensionErr is what [CLI.Extend] reported.
func (c CLI) runUpdater(
	ctx context.Context, source string, req *Request,
) (installed string, extensionErr, err error) {
	updater, err := c.build(ctx, source)
	if err != nil {
		_, _, takeErr := TakeRequest(c.DataDir)
		return "", nil, errors.Join(err, takeErr)
	}
	updater.request, updater.installing = req, c.installing
	finish := func() error { return nil }
	if c.Extend != nil {
		updater.system = updater.Method
		finish = c.Extend(ctx, updater)
	}
	installed, err = updater.Run(ctx)
	return installed, errors.Join(finish(), updater.noWayBack, updater.notFollowed), err
}

func (c CLI) build(ctx context.Context, source string) (*Updater, error) {
	if c.updater != nil {
		return c.updater(ctx, source)
	}
	return c.newUpdater(ctx, source)
}

// newUpdater makes no network request, so a rollback never needs the saved
// source to be reachable.
func (c CLI) newUpdater(ctx context.Context, source string) (*Updater, error) {
	exe, err := thisBinary()
	if err != nil {
		return nil, err
	}
	method, err := Detect(ctx, ExecRunner, c.Product, runtime.GOOS, exe, c.Running)
	if err != nil {
		return nil, err
	}
	gate, err := CalloutGate(c.DataDir, c.SetupComplete)
	if err != nil {
		return nil, err
	}
	src, err := release.ParseSource(source, c.Product.Repository, &http.Client{Transport: gate.Transport(downloadTransport())})
	if err != nil {
		return nil, err
	}
	verifier, err := release.NewVerifier(c.Product.Policy())
	if err != nil {
		return nil, err
	}
	health := c.DaemonHealth
	if runtime.GOOS == "windows" && !HasService(method) {
		health = binaryHealth(exe)
	}
	return &Updater{
		Product:      c.Product,
		Verifier:     verifier,
		Source:       src,
		Method:       method,
		DataDir:      c.DataDir,
		link:         c.link,
		DataDirTrust: c.DataDirTrust,
		ServiceDirs:  c.ServiceDirs,
		LockDir:      c.LockDir,
		Running:      c.Running,
		GOARCH:       runtime.GOARCH,
		Health:       health,
		Log:          c.Log,
		Redact:       c.Redact,
	}, nil
}

// answerTimeout is how long each step up to a download's first byte may take:
// connecting, the TLS handshake, and the wait for the answer's headers.
const answerTimeout = 30 * time.Second

// downloadTransport is what the updater downloads with. Without its limits, a
// source that takes the connection and says nothing would hold the updater, and
// with it every later update. The body has a limit in [release.ErrStalled].
func downloadTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: answerTimeout}).DialContext,
		TLSHandshakeTimeout:   answerTimeout,
		ResponseHeaderTimeout: answerTimeout,
		ForceAttemptHTTP2:     true,
		IdleConnTimeout:       90 * time.Second,
	}
}

func thisBinary() (string, error) {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", fmt.Errorf("locate this binary: %w", err)
	}
	return exe, nil
}

// CheckBuild judges a build's answer to "what are you": it must be version
// want, with or without the leading v, and have its web UI embedded.
func CheckBuild(want, version, uiBuildHash string) error {
	switch {
	case strings.TrimPrefix(version, "v") != strings.TrimPrefix(want, "v"):
		return fmt.Errorf("the build reports version %q, not %q", version, want)
	case uiBuildHash == "":
		return errors.New("the build reports no uiBuildHash: its web UI is not embedded")
	}
	return nil
}

// binaryHealth reads the installed binary's own `version --json`: a Windows
// install with no service has no daemon to ask.
func binaryHealth(exe string) func(context.Context, string) error {
	return func(ctx context.Context, want string) error {
		build, err := buildOf(ctx, exe)
		if err != nil {
			return err
		}
		return CheckBuild(want, build.Version, build.UIBuildHash)
	}
}

// build is what a product's `version --json` says.
type build struct {
	Version     string `json:"version"`
	UIBuildHash string `json:"uiBuildHash"`
}

func buildOf(ctx context.Context, exe string) (build, error) {
	out, err := ExecRunner(ctx, exe, "version", "--json")
	if err != nil {
		return build{}, err
	}
	var b build
	if err = json.Unmarshal(out, &b); err != nil {
		return build{}, fmt.Errorf("read the installed binary's version: %w", err)
	}
	return b, nil
}

// runLockHeld reports whether a run holds the run lock, without waiting and
// without keeping it.
func runLockHeld(dataDir string) (bool, error) {
	release, err := NewRunGuard(dataDir).Acquire()
	if errors.Is(err, ErrRunLockHeld) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	release()
	return false, nil
}
