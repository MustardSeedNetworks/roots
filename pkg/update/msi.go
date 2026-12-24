// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Windows Installer exit codes the update acts on.
const (
	msiInstallSuspended       = 1604
	msiSuccessRebootInitiated = 1641
	msiSuccessRebootRequired  = 3010
	msiInstallAlreadyRunning  = 1618
)

const (
	msiBusyPoll    = 10 * time.Second
	msiBusyTimeout = 5 * time.Minute
)

// installer is the Windows Installer as the update uses it.
type installer interface {
	// Command is msiexec's full path.
	Command() (string, error)
	// Installed lists the product codes installed under the product's upgrade
	// code.
	Installed() ([]string, error)
	// Property is what Windows Installer has on record for a product code, by
	// the name MsiGetProductInfo knows it by.
	Property(code, name string) (string, error)
	// FirewallRule reports whether the installed package opened the firewall.
	FirewallRule() (bool, error)
}

// msiMethod updates an install the release's MSI owns with the new release's
// MSI, the same package an administrator would run: the service, the
// scheduled task, the data directory's ACL and every shipped file move with
// the executable. The package starts the service itself.
type msiMethod struct {
	windowsMethod

	run       Runner
	installer installer
	// running is the release of the installed program, for its record.
	running string
}

func (msiMethod) Name() string { return "msi" }

func (m msiMethod) Asset(version, goarch string) (string, error) {
	if goarch != "amd64" {
		return "", fmt.Errorf("%w: no MSI is published for %s", ErrUnsupportedInstall, goarch)
	}
	return m.name + "-" + version + "-windows-" + goarch + ".msi", nil
}

// Apply upgrades the installed package. The package replaces the old one in
// one transaction, and Windows Installer puts the old one back if it fails.
//
// A release that is on record already is repaired, and only from a file with the
// name it was installed from: an administrator's may have had any, such as
// "widget-1.3.0-windows-amd64 (1).msi". If that name cannot be read, the
// installed package has to go first.
func (m msiMethod) Apply(ctx context.Context, path string) error {
	return m.alone(ctx, path, m.upgrade(ctx, path))
}

func (m msiMethod) upgrade(ctx context.Context, path string) error {
	name, err := m.installedFrom(path)
	if err != nil {
		return m.install(ctx, path, true)
	}
	if strings.EqualFold(name, filepath.Base(path)) {
		return m.install(ctx, path, false)
	}
	dir := filepath.Join(filepath.Dir(path), "as-installed")
	if err = os.RemoveAll(dir); err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	renamed := filepath.Join(dir, name)
	if err = os.Link(path, renamed); err != nil {
		return err
	}
	err = m.install(ctx, renamed, false)
	// A scanner may still be reading the file. The next repair, or the end of
	// the attempt, removes it.
	if left := os.RemoveAll(dir); left != nil {
		slog.WarnContext(ctx, "the renamed package could not be removed", "event", "update.leftover", "dir", dir, "error", left)
	}
	return err
}

// installedFrom is the name of the file that the release at path was installed
// from, and path's own if that release is not on record.
func (m msiMethod) installedFrom(path string) (string, error) {
	asset := filepath.Base(path)
	codes, err := m.installer.Installed()
	if err != nil {
		return "", err
	}
	for _, code := range codes {
		version, err := m.installer.Property(code, "VersionString")
		if err != nil {
			return "", err
		}
		if of, err := m.Asset(version, "amd64"); err != nil || of != asset {
			continue
		}
		name, err := m.installer.Property(code, "PackageName")
		if err != nil {
			return "", err
		}
		return filepath.Base(name), nil
	}
	return asset, nil
}

// Reapply removes the installed package first, because an MSI refuses to
// replace a newer version of itself.
func (m msiMethod) Reapply(ctx context.Context, path string) error {
	return m.alone(ctx, path, m.install(ctx, path, true))
}

// alone removes every other release that is still on record once the one at path is
// installed. There is one after a cut: Windows Installer first undoes the removal
// that was interrupted, and a repair does not remove other releases. They share all
// their files and the service, which stay with the release that is left. A failure is
// only logged, since everything works with both on record.
func (m msiMethod) alone(ctx context.Context, path string, installErr error) error {
	if installErr != nil {
		return installErr
	}
	if err := m.removeOthers(ctx, filepath.Base(path)); err != nil {
		slog.WarnContext(ctx, "another release is still listed as installed", "event", "update.leftover", "error", err)
	}
	return nil
}

func (m msiMethod) removeOthers(ctx context.Context, asset string) error {
	codes, err := m.installer.Installed()
	if err != nil || len(codes) < 2 {
		return err
	}
	var others []string
	for _, code := range codes {
		version, err := m.installer.Property(code, "VersionString")
		if err != nil {
			return err
		}
		if of, err := m.Asset(version, "amd64"); err != nil || of != asset {
			others = append(others, code)
		}
	}
	if len(others) == len(codes) {
		return fmt.Errorf("%s is not on record", asset)
	}
	msiexec, err := m.installer.Command()
	if err != nil {
		return err
	}
	return m.remove(ctx, msiexec, others)
}

// install runs the package at path, after removing the installed ones if replace says so.
// The verb is usually the installed executable, which Windows Installer could
// only replace at the next restart, so it is moved aside first. It goes back
// if the package leaves none in its place.
//
// From the move until the package is on there is no program under its name. A
// record beside it says which one belongs there, and the scheduled tasks put it
// back if the run does not get that far.
func (m msiMethod) install(ctx context.Context, path string, replace bool) error {
	msiexec, err := m.installer.Command()
	if err != nil {
		return err
	}
	aside, firewall, err := m.moveAside()
	if err != nil {
		return err
	}
	err = m.msiexec(ctx, msiexec, path, firewall, replace)
	if exit, ok := errors.AsType[exitCoder](err); ok && exit.ExitCode() == msiInstallSuspended {
		// An installation or a removal of the same package was cut off. Windows
		// Installer has undone it now, and has not begun this one.
		slog.WarnContext(ctx, "Windows finished undoing an interrupted installation; installing now",
			"event", "update.interrupted_undone", "package", path)
		err = m.msiexec(ctx, msiexec, path, firewall, replace)
	}
	if _, statErr := os.Lstat(m.exe); errors.Is(statErr, os.ErrNotExist) {
		return errors.Join(err, fmt.Errorf("the package installed no %s", m.exe), rename(aside, m.exe))
	}
	return err
}

// moveAside records the installed program and moves it aside. It returns whether the
// package opened the firewall, which is on record as well: once the package is
// removed, Windows no longer knows. An earlier step of the same update has moved the
// release that has to come back, so its record stays as long as that program does.
func (m msiMethod) moveAside() (aside string, firewall bool, err error) {
	record, found, err := readProgramRecord(m.exe)
	if err != nil {
		return "", false, err
	}
	if aside, err = freeOldBinary(m.exe); err != nil {
		return "", false, err
	}
	if !found {
		if record.Firewall, err = m.installer.FirewallRule(); err != nil {
			return "", false, err
		}
	}
	if !found || aside == keptProgram(m.exe) {
		// The scheduled tasks know one name only, so nothing else may hold it.
		if aside != keptProgram(m.exe) {
			return "", false, fmt.Errorf("%s is still in use; try again once the program that runs from it has ended", keptProgram(m.exe))
		}
		record.Version = strings.TrimPrefix(m.running, "v")
		if err = writeProgramRecord(m.exe, record); err != nil {
			return "", false, err
		}
	}
	if err = rename(m.exe, aside); err != nil && !found {
		err = errors.Join(err, m.ForgetProgram())
	}
	return aside, record.Firewall, err
}

// ForgetProgram ends the record: the update or the rollback it was for is over.
func (m msiMethod) ForgetProgram() error { return forgetProgram(m.exe) }

// HasService is true while the record is there as well: a package that was cut off
// may have removed the service, and the one that goes on next brings it back.
func (m msiMethod) HasService() bool {
	return m.windowsMethod.HasService() || exists(programRecordPath(m.exe))
}

// msiexec runs the removals and then the install, silently and without a
// restart. The operator's choices are kept: a firewall rule only where there
// is one, and the certificate trust as it is, because UPGRADINGPRODUCTCODE
// makes a removal the upgrade kind, which leaves trust, task and data alone.
func (m msiMethod) msiexec(ctx context.Context, msiexec, path string, firewall bool, replace bool) error {
	var replaced []string
	if replace {
		var err error
		if replaced, err = m.installer.Installed(); err != nil {
			return err
		}
	}
	if err := m.remove(ctx, msiexec, replaced); err != nil {
		return err
	}
	rule := "0"
	if firewall {
		rule = "1"
	}
	return m.runInstaller(ctx, msiexec, "/i", path, "/qn", "/norestart", "REBOOT=ReallySuppress",
		"FIREWALL="+rule, "TRUSTCERT=0", "OPENSETUP=0")
}

func (m msiMethod) remove(ctx context.Context, msiexec string, codes []string) error {
	for _, code := range codes {
		if err := m.runInstaller(ctx, msiexec, "/x", code, "/qn", "/norestart", "REBOOT=ReallySuppress",
			"UPGRADINGPRODUCTCODE="+code); err != nil {
			return fmt.Errorf("remove the installed package: %w", err)
		}
	}
	return nil
}

// exitCoder is the error of a command that ran and failed, such as
// *exec.ExitError.
type exitCoder interface {
	error
	ExitCode() int
}

// runInstaller runs msiexec, waiting while another installation holds Windows
// Installer. Success with a restart pending is success: everything is in
// place, and only a file someone else had open waits for it.
func (m msiMethod) runInstaller(ctx context.Context, msiexec string, args ...string) error {
	deadline := time.Now().Add(msiBusyTimeout)
	for {
		_, err := m.run(ctx, msiexec, args...)
		exit, ok := errors.AsType[exitCoder](err)
		if !ok {
			return err
		}
		switch exit.ExitCode() {
		case msiSuccessRebootInitiated, msiSuccessRebootRequired:
			return nil
		case msiInstallAlreadyRunning:
			if time.Now().After(deadline) {
				return err
			}
		default:
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(msiBusyPoll):
		}
	}
}
