// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/servicestop"
)

// slowPackage makes a package that installs nothing and takes 25 seconds for that.
const slowPackage = `$ErrorActionPreference = 'Stop'
$installer = New-Object -ComObject WindowsInstaller.Installer
$db = $installer.OpenDatabase($env:SLOW_MSI, 3)
$product, $package = [guid]::NewGuid().ToString('B').ToUpper(), [guid]::NewGuid().ToString('B').ToUpper()
@(
  'CREATE TABLE Property (Property CHAR(72) NOT NULL, Value LONGCHAR NOT NULL LOCALIZABLE PRIMARY KEY Property)'
  "INSERT INTO Property (Property, Value) VALUES ('ProductCode', '$product')"
  "INSERT INTO Property (Property, Value) VALUES ('ProductName', 'Roots slow test')"
  "INSERT INTO Property (Property, Value) VALUES ('ProductVersion', '1.0.0')"
  "INSERT INTO Property (Property, Value) VALUES ('ProductLanguage', '1033')"
  "INSERT INTO Property (Property, Value) VALUES ('Manufacturer', 'Roots')"
  "INSERT INTO Property (Property, Value) VALUES ('PING', '$env:SystemRoot\System32\PING.EXE')"
  'CREATE TABLE CustomAction (Action CHAR(72) NOT NULL, Type SHORT NOT NULL, Source CHAR(72), Target CHAR(255) PRIMARY KEY Action)'
  "INSERT INTO CustomAction (Action, Type, Source, Target) VALUES ('Slow', 50, 'PING', '-n 26 127.0.0.1')"
  'CREATE TABLE InstallExecuteSequence (Action CHAR(72) NOT NULL, Condition CHAR(255), Sequence SHORT PRIMARY KEY Action)'
  "INSERT INTO InstallExecuteSequence (Action, Sequence) VALUES ('Slow', 100)"
) | ForEach-Object { $view = $db.OpenView($_); $view.Execute(); $view.Close() }
$about = $db.SummaryInformation(5)
$about.Property(7) = 'x64;1033'
$about.Property(9) = $package
$about.Property(14) = 200
$about.Property(15) = 2
$about.Persist()
$db.Commit()
`

// installSlowly returns when Windows Installer is in the middle of [slowPackage].
func installSlowly(t *testing.T) (ended <-chan error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "slow.msi")
	build := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", slowPackage)
	build.Env = append(build.Environ(), "SLOW_MSI="+file)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("make the package: %v\n%s", err, out)
	}
	install := exec.CommandContext(t.Context(), "msiexec.exe", "/i", file, "/qn")
	if err := install.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- install.Wait() }()
	time.Sleep(3 * time.Second)
	return done
}

// The run that a real installer turns away is not the only one after a start.
func TestTheEndOfACutUpgradeWaitsForAnInstaller(t *testing.T) {
	name, _ := serviceTest(t, "runs", startType(mgr.StartManual))
	onHost(t, name, windowsHost.stop)
	runStep(t, name, keep)
	runStep(t, name, write)
	onHost(t, name, windowsHost.start) // the computer stopped before settle, and has started
	restarted(t, name)

	ended := installSlowly(t)
	if err := SettleLeft(name, t.Output()); err != nil {
		t.Error(err)
	}
	select {
	case err := <-ended:
		t.Fatalf("the installer had ended already, so this test shows nothing: %v", err)
	default:
	}
	onHost(t, name, func(h windowsHost) error {
		status, err := h.svc.Query()
		if status.State != svc.Running {
			t.Errorf("state %d during the installer, want it left running", status.State)
		}
		return err
	})
	if err := <-ended; err != nil {
		t.Fatalf("the slow installer: %v", err)
	}
	if !LeftUpgrade(name) {
		t.Error("the updater does not find what the run during the installer has left")
	}
	if err := SettleLeft(name, t.Output()); err != nil {
		t.Error(err)
	}
	if LeftUpgrade(name) {
		t.Error("the updater still finds that something is left")
	}
	restarts(t, name, time.Second)
	runStep(t, name, forget)
	noNotes(t, name)
}

func TestTheUpdaterLeavesAServiceToTheInstallerThatHasDisabledIt(t *testing.T) {
	name, before := serviceTest(t, "runs", startAuto)
	disable := func(installer bool) {
		t.Helper()
		onHost(t, name, func(h windowsHost) error { _, err := servicestop.Disable(h.svc, installer); return err })
	}
	release := func(ctx context.Context, patience time.Duration) (err error) {
		onHost(t, name, func(h windowsHost) error { err = servicestop.Release(ctx, h.svc, patience); return nil })
		return err
	}

	ended := installSlowly(t)

	// What the updater has disabled is its own, whatever else is installed meanwhile.
	disable(false)
	if err := release(t.Context(), 0); err != nil || isDisabled(t, name) {
		t.Errorf("the updater's own: %v, disabled %t", err, isDisabled(t, name))
	}
	// An installer takes it over.
	disable(false)
	disable(true)
	if err := release(t.Context(), 2*time.Second); !errors.Is(err, servicestop.ErrInstallerRuns) || !isDisabled(t, name) {
		t.Errorf("during the installer: %v, disabled %t", err, isDisabled(t, name))
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	began := time.Now()
	if err := release(stopped, time.Minute); !errors.Is(err, servicestop.ErrInstallerRuns) || !errors.Is(err, context.Canceled) || time.Since(began) > 5*time.Second {
		t.Errorf("cancelled: %v after %s", err, time.Since(began))
	}
	select {
	case err := <-ended:
		t.Fatalf("the installer had ended already, so this test shows nothing: %v", err)
	default:
	}
	if err := release(t.Context(), time.Minute); err != nil {
		t.Errorf("with the patience for the installer to end: %v", err)
	}
	if err := <-ended; err != nil {
		t.Fatalf("the slow installer: %v", err)
	}
	if after := stateOf(t, name); after.Start != before.Start || !after.Settings.equal(before.Settings) {
		t.Errorf("before %+v\nafter %+v", before, after)
	}
	if held, err := keptsettings.HeldOff(name); held != nil || err != nil {
		t.Errorf("the record stayed: %+v, %v", held, err)
	}
}

func TestLooksWhileTheServiceIsDisabledAndReleased(t *testing.T) {
	name, before := serviceTest(t, "runs", startAuto)
	stop, looked := make(chan struct{}), make(chan int)
	go func() {
		looks := 0
		_ = withHost(name, func(h host) error {
			for {
				select {
				case <-stop:
					return nil
				default:
					_, _ = servicestop.Held(h.(windowsHost).svc)
					looks++
				}
			}
		})
		looked <- looks
	}()
	onHost(t, name, func(h windowsHost) error {
		for range 100 {
			if _, err := servicestop.Disable(h.svc, false); err != nil {
				return err
			}
			if held, err := servicestop.Held(h.svc); held == nil || err != nil {
				t.Errorf("disabled, and the record is %+v, %v", held, err)
			}
			if err := servicestop.Release(t.Context(), h.svc, 0); err != nil {
				return err
			}
		}
		return nil
	})
	close(stop)
	if t.Logf("%d looks", <-looked); isDisabled(t, name) || !same(before, stateOf(t, name)) {
		t.Errorf("before %+v\nafter %+v", before, stateOf(t, name))
	}
}

// A release that is cut off, or fails, after the start type is set still owes the delay.
func TestAReleaseThatWasCutOffIsFinishedByTheNextRun(t *testing.T) {
	name, _ := serviceTest(t, "runs", startAuto)
	onHost(t, name, func(h windowsHost) error { return h.setStart(startAuto, false) })
	if err := keptsettings.HoldOff(name, keptsettings.Start{Type: mgr.StartAutomatic, Delayed: true}); err != nil {
		t.Fatal(err)
	}
	onHost(t, name, windowsHost.tidyHeldOff)
	if now := stateOf(t, name); now.Settings[delayedStart].number() != 1 {
		t.Errorf("the delay is not back: %+v", now)
	}
	if held, err := keptsettings.HeldOff(name); held != nil || err != nil {
		t.Errorf("the record stayed: %+v, %v", held, err)
	}
}
