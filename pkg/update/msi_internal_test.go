// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	fakeProductCode = "{11111111-2222-3333-4444-555555555555}"
	fakeMSIPath     = "widget-1.3.0-windows-amd64.msi"
)

type fakeInstaller struct {
	installed []string
	firewall  bool
}

func (fakeInstaller) Command() (string, error)       { return "msiexec.exe", nil }
func (f fakeInstaller) Installed() ([]string, error) { return f.installed, nil }
func (f fakeInstaller) FirewallRule() (bool, error)  { return f.firewall, nil }

// msiRun is one msiexec run: exe is what it leaves installed, "" for nothing,
// and exit is its exit code.
type msiRun struct {
	exe  string
	exit int
}

// msiFixture is an installed widget.exe whose msiexec does what runs says.
func msiFixture(t *testing.T, pkg fakeInstaller, runs ...msiRun) (msiMethod, *[]string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "widget.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(append([]string{name}, args...), " "))
		if len(calls) > len(runs) {
			t.Fatalf("unexpected run %v", calls)
		}
		result := runs[len(calls)-1]
		if result.exe != "" {
			if err := os.WriteFile(exe, []byte(result.exe), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return nil, exitError(t, result.exit)
	}
	return msiMethod{windowsMethod: windowsMethod{name: "widget", exe: exe}, run: run, installer: pkg}, &calls
}

// exitError is the error of a command that exits with code, nil for 0. Only
// Windows exit codes go above 255, so the code travels in a wrapper there.
func exitError(t *testing.T, code int) error {
	t.Helper()
	if code == 0 {
		return nil
	}
	return fmt.Errorf("msiexec: %w", fakeExit(code))
}

type fakeExit int

func (e fakeExit) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e fakeExit) ExitCode() int { return int(e) }

func installedExe(t *testing.T, m msiMethod) string {
	t.Helper()
	got, err := os.ReadFile(m.exe)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestMSIApplyKeepsTheOperatorsChoices(t *testing.T) {
	for _, tc := range []struct {
		firewall bool
		want     string
	}{
		{true, "FIREWALL=1"},
		{false, "FIREWALL=0"},
	} {
		m, calls := msiFixture(t, fakeInstaller{installed: []string{fakeProductCode}, firewall: tc.firewall}, msiRun{exe: "new"})
		if err := m.Apply(t.Context(), fakeMSIPath); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		want := []string{"msiexec.exe /i " + fakeMSIPath + " /qn /norestart REBOOT=ReallySuppress " + tc.want + " TRUSTCERT=0 OPENSETUP=0"}
		if !slices.Equal(*calls, want) {
			t.Errorf("runs = %q, want %q", *calls, want)
		}
		if got := installedExe(t, m); got != "new" {
			t.Errorf("installed %q, want the package's", got)
		}
	}
}

// An MSI will not go back a version, so the installed one is removed first, as
// an upgrade would: a plain uninstall also withdraws the certificate trust.
func TestMSIReapplyRemovesTheInstalledPackageFirst(t *testing.T) {
	m, calls := msiFixture(t, fakeInstaller{installed: []string{fakeProductCode}}, msiRun{}, msiRun{exe: "previous"})
	if err := m.Reapply(t.Context(), fakeMSIPath); err != nil {
		t.Fatalf("Reapply: %v", err)
	}
	if len(*calls) != 2 ||
		(*calls)[0] != "msiexec.exe /x "+fakeProductCode+" /qn /norestart REBOOT=ReallySuppress UPGRADINGPRODUCTCODE="+fakeProductCode ||
		!strings.HasPrefix((*calls)[1], "msiexec.exe /i "+fakeMSIPath) {
		t.Fatalf("runs = %q", *calls)
	}
	if got := installedExe(t, m); got != "previous" {
		t.Errorf("installed %q", got)
	}
}

// Windows Installer undoes a failed package, but it cannot put back the
// executable that was moved aside before it started.
func TestMSIFailurePutsTheExecutableBack(t *testing.T) {
	m, _ := msiFixture(t, fakeInstaller{installed: []string{fakeProductCode}}, msiRun{exit: 1603})
	if err := m.Apply(t.Context(), fakeMSIPath); err == nil || !strings.Contains(err.Error(), "1603") {
		t.Fatalf("Apply = %v, want exit 1603", err)
	}
	if got := installedExe(t, m); got != "old" {
		t.Errorf("installed %q, want the old executable", got)
	}
}

func TestMSIRestartPendingIsSuccess(t *testing.T) {
	m, _ := msiFixture(t, fakeInstaller{}, msiRun{exe: "new", exit: msiSuccessRebootRequired})
	if err := m.Apply(t.Context(), fakeMSIPath); err != nil {
		t.Fatalf("Apply = %v", err)
	}
}

func TestMSIWaitsForAnotherInstallation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := msiRun{exit: msiInstallAlreadyRunning}
		m, calls := msiFixture(t, fakeInstaller{}, busy, busy, msiRun{exe: "new"})
		start := time.Now()
		if err := m.Apply(t.Context(), fakeMSIPath); err != nil {
			t.Fatalf("Apply = %v", err)
		}
		if len(*calls) != 3 || time.Since(start) != 2*msiBusyPoll {
			t.Errorf("%d runs in %s, want 3 in %s", len(*calls), time.Since(start), 2*msiBusyPoll)
		}
	})
}

func TestMSIAsset(t *testing.T) {
	m := msiMethod{windowsMethod: windowsMethod{name: "widget"}}
	if got, err := m.Asset("1.3.0", "amd64"); err != nil || got != fakeMSIPath {
		t.Errorf("Asset = %q, %v", got, err)
	}
	if _, err := m.Asset("1.3.0", "arm64"); !errors.Is(err, ErrUnsupportedInstall) {
		t.Errorf("arm64 Asset = %v, want ErrUnsupportedInstall", err)
	}
}

// ExecRunner's failure is what runInstaller reads the exit code from.
func TestExecErrorsCarryAnExitCode(t *testing.T) {
	var err error = &exec.ExitError{}
	if _, ok := errors.AsType[exitCoder](err); !ok {
		t.Fatal("exec.ExitError has no exit code")
	}
}
