// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// Windows Installer first undoes a removal that was cut off, so the release that was
// being removed is then on record beside the one that runs, and Settings > Apps lists
// the product twice. The two share every file and the service. The other one is
// removed once no attempt needs it any more, and only while the package of the one
// that runs is at hand to repair with.

// repairName is the package of the installed release, in the updater's own folder. It
// is there only while Windows lists another release, and there is never more than one.
const repairName = "repair"

// removalName says what the installed release had before another one's entry was
// removed. It stays until all of it is there again, so that a run after a cut, or
// after a repair that failed, still knows what to repair.
const (
	removalName     = "removal.json"
	maxRemovalBytes = 64 << 10
	// maxRemovalTries bounds how often one removal stops the service.
	maxRemovalTries = 3
)

type entryRemoval struct {
	Version string `json:"version"`
	// Name is what Windows calls the product.
	Name  string   `json:"name"`
	Parts []string `json:"parts"`
	// Certificate is the fingerprint of the certificate that the service served last.
	Certificate string `json:"certificate,omitempty"`
	Tries       int    `json:"tries"`
	// Running is true while a try runs, so also after one that was cut off, and after
	// one whose run of Windows Installer failed, which can have been cut off as well.
	Running bool `json:"running,omitempty"`
	GaveUp  bool `json:"gaveUp,omitempty"`
}

// begunRemoval is the removal that an earlier run began for version and did not end,
// or nil.
func (u *Updater) begunRemoval(version string) (*entryRemoval, error) {
	root, err := openPrivateDir(u.runningDir(), u.DataDirTrust)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var begun entryRemoval
	found, err := readCapped(root, removalName, maxRemovalBytes, &begun)
	if err != nil || !found || begun.Version != version {
		return nil, err
	}
	return &begun, nil
}

func (u *Updater) saveRemoval(removal *entryRemoval) error {
	encoded, err := json.Marshal(removal)
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(u.runningDir(), removalName), encoded, 0o600)
}

// endRemoval forgets the removal. Its record goes last.
func (u *Updater) endRemoval() error {
	if err := u.dropService(u.runningDir()); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(u.runningDir(), removalName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// entryKeeper is a method whose releases Windows lists.
type entryKeeper interface {
	// otherEntries are the product codes on record besides the one of version. The
	// error is errNotOnRecord if that one is not there.
	otherEntries(version string) (own string, others []string, err error)
}

// keepForRepair keeps the package of version, in dir, when what dir is for has ended
// and Windows lists another release as well. Without it the entry only stays longer.
func (u *Updater) keepForRepair(ctx context.Context, log *slog.Logger, dir, version string) {
	method, ok := u.systemMethod().(entryKeeper)
	if !ok || !exists(dir) {
		return
	}
	_, others, err := method.otherEntries(version)
	if err == nil && len(others) == 0 {
		return
	}
	if err == nil {
		kept := filepath.Join(u.runningDir(), repairName)
		next := kept + ".new"
		if err = os.RemoveAll(next); err == nil {
			err = rename(dir, next)
		}
		if err == nil {
			err = errors.Join(os.RemoveAll(kept), rename(next, kept))
		}
	}
	if err != nil {
		log.WarnContext(ctx, "the package to repair with was not kept", "event", "update.repair_not_kept", "error", err)
	}
}

func (u *Updater) forgetRepair() error {
	kept := filepath.Join(u.runningDir(), repairName)
	return errors.Join(os.RemoveAll(kept), os.RemoveAll(kept+".new"))
}

// errNothingToRepairWith leaves both entries, which harms nothing.
var errNothingToRepairWith = errors.New("the installed release's package is not at hand")

// oneEntry removes what Windows lists beside the installed release. That is the end of
// every run, whatever came of it. A failure is only logged, since the product works
// with both on record, and the next run tries again.
func (c CLI) oneEntry(ctx context.Context) {
	if runtime.GOOS != "windows" {
		return
	}
	u, err := c.newUpdater(ctx, DefaultSource)
	if err != nil {
		return // the run itself has said so
	}
	method, ok := u.systemMethod().(msiMethod)
	if zipped, isZip := u.systemMethod().(windowsMethod); isZip {
		// A removal that was cut off may have left no release on record.
		method, ok = u.unfinishedRemoval(zipped)
	}
	if !ok {
		return
	}
	u.Method = method
	version, err := reportedVersion(ctx, method.exe)
	if err == nil {
		err = u.removeOtherEntries(context.WithoutCancel(ctx), method, version)
	}
	if errors.Is(err, errNothingToRepairWith) {
		c.Log.InfoContext(ctx, "another release's entry in Windows stays until the next release",
			"event", "update.other_entry_kept", "reason", err)
	} else if err != nil {
		c.Log.WarnContext(ctx, "another release's entry in Windows is not cleared away yet; the next run looks again",
			"event", "update.other_entry_kept", "error", err)
	}
}

// unfinishedRemoval is the package's method for an install whose removal of an entry
// was cut off.
func (u *Updater) unfinishedRemoval(zipped windowsMethod) (msiMethod, bool) {
	if u.findPlace() != nil || !exists(filepath.Join(u.runningDir(), removalName)) {
		return msiMethod{}, false
	}
	packaged, err := packageAt(u.Product.WindowsPackage, zipped.exe)
	return msiMethod{windowsMethod: zipped, run: ExecRunner, installer: packaged, running: u.Running}, err == nil && packaged != nil
}

// removeOtherEntries leaves version, which is installed, as the only release on record.
func (u *Updater) removeOtherEntries(ctx context.Context, m msiMethod, version string) error {
	if err := u.findPlace(); err != nil {
		return err
	}
	ended, err := u.holdRunning()
	if errors.Is(err, ErrUpdateRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer ended()
	if u.unfinished() {
		return nil // undoing it may need the other release's entry
	}
	kept := filepath.Join(u.runningDir(), repairName)
	begun, err := u.begunRemoval(version)
	if err != nil {
		return err
	}
	own, others, err := m.otherEntries(version)
	if err != nil && (begun == nil || !errors.Is(err, errNotOnRecord)) {
		return err // but if a removal took the entry, the repair brings it back
	}
	switch {
	case begun == nil && len(others) == 0:
		return errors.Join(u.endRemoval(), u.forgetRepair())
	case begun != nil && begun.GaveUp && !u.complete(ctx, m, begun):
		return nil
	}
	if begun == nil || begun.Tries == 0 { // later it is a try that has left it stopped
		if err = u.checkStopped(ctx); errors.Is(err, ErrServiceStopped) {
			return nil // what follows would start it
		} else if err != nil {
			return err
		}
	}
	unlock, err := NewRunGuard(u.DataDir).Acquire()
	if errors.Is(err, ErrRunLockHeld) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()
	if begun == nil {
		if begun, err = u.newRemoval(ctx, m, own, version); err != nil {
			return err
		}
	}
	if begun.Tries > 0 && !begun.Running && u.complete(ctx, m, begun) {
		u.resumeService(ctx, u.log(), u.runningDir())
		if err = u.Method.Start(ctx); err != nil {
			return err
		}
		return errors.Join(u.endRemoval(), u.forgetRepair())
	}
	if begun.Tries < maxRemovalTries {
		path, err := u.verifyKept(kept, version)
		if err != nil {
			var inPoint error
			if path, inPoint = u.verifyKept(filepath.Join(u.rollbackDir(), nextName), version); inPoint != nil {
				return fmt.Errorf("%w: %w", errNothingToRepairWith, errors.Join(err, inPoint))
			}
		}
		err = u.removeEntries(ctx, m, others, path, begun)
		if !u.stopNoted.IsZero() {
			u.forgetStop(ctx)
		}
		if err == nil {
			u.log().InfoContext(ctx, "removed the entry of a release that is no longer installed",
				"event", "update.other_entry_removed", "installed", version)
			return errors.Join(u.endRemoval(), u.forgetRepair())
		}
		if begun.Tries < maxRemovalTries {
			return errors.Join(err, u.saveRemoval(begun))
		}
	}
	return u.giveUp(ctx, m, begun)
}

// newRemoval is what there is of version, which has to be healthy.
func (u *Updater) newRemoval(ctx context.Context, m msiMethod, own, version string) (*entryRemoval, error) {
	if err := u.Health(ctx, version); err != nil {
		return nil, fmt.Errorf("%s is not healthy: %w", version, err)
	}
	name, err := m.installer.Property(own, "InstalledProductName")
	if err != nil {
		return nil, err
	}
	begun := &entryRemoval{Version: version, Name: name}
	begun.Parts, err = u.parts(ctx, m, begun)
	return begun, errors.Join(err, u.dropService(u.runningDir()))
}

// complete reports that the installed release is whole again and the only one on
// record, such as after an administrator has installed its package again.
func (u *Updater) complete(ctx context.Context, m msiMethod, begun *entryRemoval) bool {
	now, err := u.parts(ctx, m, begun)
	if err != nil || len(missing(begun.Parts, now)) > 0 {
		return false
	}
	_, others, err := m.otherEntries(begun.Version)
	return err == nil && len(others) == 0 && u.Health(ctx, begun.Version) == nil
}

// giveUp says once what is wrong. Another release, or this one installed again, ends it.
// The service runs from here on: a last try that was cut off may have left it stopped,
// or without its environment.
func (u *Updater) giveUp(ctx context.Context, m msiMethod, begun *entryRemoval) error {
	if begun.Running {
		u.resumeService(ctx, u.log(), u.runningDir())
	}
	down := u.startHealthy(ctx, begun.Version, time.Now().Add(StartLimit))
	if errors.Is(down, errNotStarted) {
		down = u.startLater(down)
	}
	now, err := u.parts(ctx, m, begun)
	lost := missing(begun.Parts, now)
	if err != nil || len(lost) == 0 {
		lost = []string{"nothing that can be named"}
	}
	advice := fmt.Sprintf("Install the package of %s %s again", begun.Name, begun.Version)
	if slices.Contains(lost, firewallPart) { // which that does not bring back
		advice += ", and allow " + begun.Name + " in Windows Firewall"
	}
	if down != nil {
		advice = "The service of " + begun.Name + " does not run as it should. " + advice
	}
	u.log().ErrorContext(ctx, fmt.Sprintf(
		"Another release's entry could not be removed cleanly in %d tries, and nothing more is tried. %s", begun.Tries, advice),
		"event", "update.other_entry_given_up", "installed", begun.Version, "missing", strings.Join(lost, ", "), "error", errors.Join(err, down))
	begun.GaveUp, begun.Running = true, false
	return u.saveRemoval(begun)
}

// removeEntries removes others. The upgrade kind of removal, which leaves the trust,
// the tasks and the data alone, ends the service's program, so the service is stopped
// first. If anything that begun names is gone afterwards, the package at path puts it
// back. That includes what an administrator took away by hand since an earlier try.
func (u *Updater) removeEntries(ctx context.Context, m msiMethod, others []string, path string, begun *entryRemoval) error {
	msiexec, err := m.installer.Command()
	if err != nil {
		return err
	}
	cut := begun.Running
	if begun.Tries > 0 {
		u.resumeService(ctx, u.log(), u.runningDir())
	}
	begun.Tries, begun.Running = begun.Tries+1, true
	if err = u.saveRemoval(begun); err != nil {
		return err
	}
	if err = u.stop(ctx); err != nil {
		begun.Running = cut
		return errors.Join(fmt.Errorf("stop the service: %w", err), u.startNowOrLater(ctx))
	}
	if err = u.saveService(u.runningDir()); err != nil {
		begun.Running = cut
		return errors.Join(err, u.startNowOrLater(ctx))
	}
	if cut {
		if others, err = u.undoCut(ctx, m, path, begun); err != nil {
			return errors.Join(err, u.startNowOrLater(ctx))
		}
	}
	done := m.remove(ctx, msiexec, others)
	now, err := u.parts(ctx, m, begun)
	if lost := missing(begun.Parts, now); err == nil && len(lost) > 0 {
		u.log().ErrorContext(ctx, "removing another release's entry took something of the installed one; repairing it",
			"event", "update.repairing", "installed", begun.Version, "missing", strings.Join(lost, ", "))
		err = m.repair(ctx, path, begun, lost)
	}
	done = errors.Join(done, err)
	begun.Running = done != nil
	if err = u.startHealthy(ctx, begun.Version, time.Now().Add(StartLimit)); err != nil {
		u.log().ErrorContext(ctx, "the product does not run as it should after another release's entry was removed",
			"event", "update.unhealthy_after_removal", "installed", begun.Version, "error", err)
		if errors.Is(err, errNotStarted) {
			err = u.startLater(err)
		}
		return errors.Join(done, err)
	}
	if now, err = u.parts(ctx, m, begun); err == nil {
		if lost := missing(begun.Parts, now); len(lost) > 0 {
			err = fmt.Errorf("missing: %s", strings.Join(lost, ", "))
		}
	}
	return errors.Join(done, err)
}

// undoCut has Windows Installer undo the run that was cut off, which it does no sooner
// than at its next one, and returns the other entries on record then. Until that is
// done the entry that was being removed looks gone, and it would come back later.
func (u *Updater) undoCut(ctx context.Context, m msiMethod, path string, begun *entryRemoval) ([]string, error) {
	err := m.repair(ctx, path, begun, nil)
	if exit, ok := errors.AsType[exitCoder](err); ok && exit.ExitCode() == msiInstallSuspended {
		err = nil // that run was of the same package, so the undoing was all of this one
	}
	_, others, lookErr := m.otherEntries(begun.Version)
	if errors.Is(lookErr, errNotOnRecord) {
		lookErr = nil // the repair brings it back
	}
	if err = errors.Join(err, lookErr); err != nil {
		return nil, fmt.Errorf("undo the removal that was cut off: %w", err)
	}
	u.log().WarnContext(ctx, "Windows has undone what was cut off; removing what is on record beside the installed release",
		"event", "update.interrupted_undone", "installed", begun.Version, "entries", len(others))
	return others, nil
}

func missing(before, after []string) (lost []string) {
	for _, part := range before {
		if !slices.Contains(after, part) {
			lost = append(lost, part)
		}
	}
	return lost
}

// What the package sets up outside its folder is compared by what it is for. The rule
// and the certificate that a repair brings may be others than before.
const (
	firewallPart    = "firewall rule"
	certificatePart = "trust of the service's certificate"
	servicePart     = "service"
)

// parts names what the installed release consists of outside its data. A service that
// runs says which certificate it serves; begun remembers that.
func (u *Updater) parts(ctx context.Context, m msiMethod, begun *entryRemoval) ([]string, error) {
	if holder, running, err := instance.Probe(u.DataDir); err == nil && running && holder.Certificate != "" {
		begun.Certificate = holder.Certificate
	}
	parts, err := m.installer.Parts(begun.Name, begun.Certificate)
	if err != nil {
		return nil, err
	}
	switch _, _, err = m.otherEntries(begun.Version); {
	case err == nil:
		parts = append(parts, "entry in Settings > Apps")
	case !errors.Is(err, errNotOnRecord):
		return nil, err
	}
	if checkProgram(ctx, m.exe, begun.Version) == nil {
		parts = append(parts, "program")
	}
	if m.windowsMethod.HasService() {
		parts = append(parts, servicePart)
	}
	return parts, nil
}

var errNotOnRecord = errors.New("the installed release is not on record")

func (m msiMethod) otherEntries(version string) (own string, others []string, err error) {
	codes, err := m.installer.Installed()
	if err != nil {
		return "", nil, err
	}
	for _, code := range codes {
		of, err := m.installer.Property(code, "VersionString")
		if err != nil {
			return "", nil, err
		}
		if of == version && own == "" {
			own = code
		} else {
			others = append(others, code)
		}
	}
	if own == "" {
		return "", others, fmt.Errorf("%w: %s", errNotOnRecord, version)
	}
	return own, others, nil
}

// repair puts the installed release's package on again. The program that runs is that
// release's already, so Windows Installer has no need to replace it. That brings the
// tasks and the trust back. The rule and the service belong to components, which are
// installed again only if asked for, and then all of them. So that is left out if the
// firewall was closed: it would open it.
func (m msiMethod) repair(ctx context.Context, path string, begun *entryRemoval, lost []string) error {
	msiexec, err := m.installer.Command()
	if err != nil {
		return err
	}
	firewall := slices.Contains(begun.Parts, firewallPart)
	var again []string
	if _, _, err = m.otherEntries(begun.Version); err == nil && firewall &&
		(slices.Contains(lost, firewallPart) || slices.Contains(lost, servicePart)) {
		again = []string{"REINSTALL=ALL"}
	}
	return m.fromInstalledName(ctx, path, func(path string, replace bool) error {
		if replace {
			return errors.New("the name of the installed package is not on record")
		}
		return m.put(ctx, msiexec, path, firewall, slices.Contains(lost, certificatePart), again...)
	})
}
