// SPDX-License-Identifier: BUSL-1.1

package windowstest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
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

// SlowPackage is the path of a new [slowPackage]. Until the test ends, no other test gets
// one: Windows runs one installation at a time, and each test wants it to be its own.
func SlowPackage(t testing.TB) (file string) {
	t.Helper()
	holdInstaller(t)
	file = filepath.Join(t.TempDir(), "slow.msi")
	build := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", slowPackage)
	build.Env = append(build.Environ(), "SLOW_MSI="+file)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("make the package: %v\n%s", err, out)
	}
	return file
}

// InstallSlowly returns when Windows Installer is in the middle of a [SlowPackage].
func InstallSlowly(t testing.TB, file string) (ended <-chan error) {
	t.Helper()
	install := exec.CommandContext(t.Context(), "msiexec.exe", "/i", file, "/qn")
	if err := install.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- install.Wait() }()
	time.Sleep(3 * time.Second)
	return done
}

// holdInstaller waits for the tests in other processes too, which testparts runs beside this one.
func holdInstaller(t testing.TB) {
	t.Helper()
	lock, err := os.OpenFile(filepath.Join(os.TempDir(), "roots-windowstest-installer.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() }) // which gives the lock back
	err = windows.LockFileEx(windows.Handle(lock.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, new(windows.Overlapped))
	if err != nil {
		t.Fatalf("wait for the other tests that install a package: %v", err)
	}
}
