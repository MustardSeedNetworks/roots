// SPDX-License-Identifier: BUSL-1.1

package windowstest

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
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

// SlowPackage is the path of a new [slowPackage].
func SlowPackage(t testing.TB) (file string) {
	t.Helper()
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
