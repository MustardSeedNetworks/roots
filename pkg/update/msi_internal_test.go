// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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

var previousRelease = map[string]string{"VersionString": "1.2.0"}

type fakeInstaller struct {
	installed []string
	firewall  bool
	// properties is the record of every installed code.
	properties map[string]string
}

func (fakeInstaller) Command() (string, error)       { return "msiexec.exe", nil }
func (f fakeInstaller) Installed() ([]string, error) { return f.installed, nil }
func (f fakeInstaller) Property(_, name string) (string, error) {
	if value, ok := f.properties[name]; ok {
		return value, nil
	}
	return "", errors.New("unknown property " + name)
}
func (f fakeInstaller) FirewallRule() (bool, error)          { return f.firewall, nil }
func (fakeInstaller) Parts(string, string) ([]string, error) { return nil, nil }
func (fakeInstaller) Local(string) (bool, error)             { return true, nil }
func (fakeInstaller) Working() (bool, error)                 { return false, nil }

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
		// Each package has to know that the updater runs it, in a removal and on the way back too.
		if !slices.Contains(args, "UPDATER=1") {
			t.Errorf("%s %q does not say that the updater runs it", name, args)
		}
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
	return msiMethod{windowsMethod: windowsMethod{name: "widget", exe: exe}, run: run, installer: pkg, running: "v1.2.0"}, &calls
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
		m, calls := msiFixture(t, fakeInstaller{installed: []string{fakeProductCode}, firewall: tc.firewall, properties: previousRelease}, msiRun{exe: "new"})
		if err := m.Apply(t.Context(), fakeMSIPath); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		want := []string{"msiexec.exe /i " + fakeMSIPath + " /qn /norestart REBOOT=ReallySuppress " + tc.want + " TRUSTCERT=0 OPENSETUP=0 UPDATER=1"}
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
		(*calls)[0] != "msiexec.exe /x "+fakeProductCode+" /qn /norestart REBOOT=ReallySuppress UPGRADINGPRODUCTCODE="+fakeProductCode+" UPDATER=1" ||
		!strings.HasPrefix((*calls)[1], "msiexec.exe /i "+fakeMSIPath) {
		t.Fatalf("runs = %q", *calls)
	}
	if got := installedExe(t, m); got != "previous" {
		t.Errorf("installed %q", got)
	}
}

// Windows Installer repairs a release only from a file with the name that it was
// installed from. An upgrade from an older one keeps the name it has.
func TestMSIApplyUsesTheNameTheReleaseWasInstalledFrom(t *testing.T) {
	const renamed = "widget-1.3.0-windows-amd64 (1).msi"
	older := map[string]string{"VersionString": "1.2.0", "PackageName": renamed}
	for name, tc := range map[string]struct {
		record map[string]string
		want   string
	}{
		"from a renamed file": {map[string]string{"VersionString": "1.3.0", "PackageName": renamed}, filepath.Join("as-installed", renamed)},
		"from its own file":   {map[string]string{"VersionString": "1.3.0", "PackageName": fakeMSIPath}, fakeMSIPath},
		"an older release":    {older, fakeMSIPath},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, fakeMSIPath)
			left := filepath.Join(dir, "as-installed", renamed) // by a run that was cut short
			if err := os.Mkdir(filepath.Dir(left), 0o700); err != nil {
				t.Fatal(err)
			}
			for file, body := range map[string]string{path: "package", left: "left"} {
				if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			m, calls := msiFixture(t, fakeInstaller{installed: []string{fakeProductCode}, properties: tc.record}, msiRun{exe: "new"})
			run := m.run
			m.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if got, err := os.ReadFile(args[1]); err != nil || string(got) != "package" {
					t.Errorf("%s holds %q, %v; want the package", args[1], got, err)
				}
				return run(ctx, name, args...)
			}
			if err := m.Apply(t.Context(), path); err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if want := "msiexec.exe /i " + filepath.Join(dir, tc.want) + " /qn"; !strings.HasPrefix((*calls)[0], want) {
				t.Errorf("ran %q, want %q", (*calls)[0], want)
			}
			if tc.want != fakeMSIPath && exists(filepath.Dir(left)) {
				t.Error("the renamed package is left behind")
			}
		})
	}
}

// What cannot be cleared away after a repair does not make the repair a failure.
func TestMSIApplySucceedsWhenTheRenamedPackageStays(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fakeMSIPath)
	if err := os.WriteFile(path, []byte("package"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _ := msiFixture(t, fakeInstaller{installed: []string{fakeProductCode}, properties: map[string]string{
		"VersionString": "1.3.0", "PackageName": "renamed.msi",
	}}, msiRun{exe: "new"})
	run := m.run
	m.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		// Windows deletes no file that is open, others none in a closed folder.
		held, err := os.Open(args[1])
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = held.Close() })
		chmod := func(perm fs.FileMode) error { return os.Chmod(filepath.Dir(args[1]), perm) }
		if err = chmod(0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = chmod(0o700) })
		return run(ctx, name, args...)
	}
	if err := m.Apply(t.Context(), path); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !exists(filepath.Join(dir, "as-installed")) {
		t.Skip("nothing holds the renamed package here")
	}
	if got := installedExe(t, m); got != "new" {
		t.Errorf("installed %q, want the package's", got)
	}
}

func TestMSIApplyRemovesAReleaseWhoseFileNameCannotBeRead(t *testing.T) {
	m, calls := msiFixture(t, fakeInstaller{
		installed: []string{fakeProductCode}, properties: map[string]string{"VersionString": "1.3.0"},
	}, msiRun{}, msiRun{exe: "new"})
	if err := m.Apply(t.Context(), fakeMSIPath); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(*calls) != 2 || !strings.HasPrefix((*calls)[0], "msiexec.exe /x "+fakeProductCode) {
		t.Errorf("runs = %q, want the removal first", *calls)
	}
}

// Windows Installer undoes a failed package, but it cannot put back the
// executable that was moved aside before it started.
func TestMSIFailurePutsTheExecutableBack(t *testing.T) {
	m, _ := msiFixture(t, fakeInstaller{installed: []string{fakeProductCode}, properties: previousRelease}, msiRun{exit: 1603})
	if err := m.Apply(t.Context(), fakeMSIPath); err == nil || !strings.Contains(err.Error(), "1603") {
		t.Fatalf("Apply = %v, want exit 1603", err)
	}
	if got := installedExe(t, m); got != "old" {
		t.Errorf("installed %q, want the old executable", got)
	}
}

// changingInstaller lists other packages each time it is asked.
type changingInstaller struct {
	fakeInstaller

	lists *[][]string
}

func (c changingInstaller) Installed() ([]string, error) {
	next := (*c.lists)[0]
	*c.lists = (*c.lists)[1:]
	if next == nil {
		return nil, errors.New("the record cannot be read")
	}
	return next, nil
}

// An installation of the same package was cut off: Windows Installer undoes it, says
// so with 1604, and has not begun the one it was asked for.
func TestMSIAfterItsOwnInstallationWasCutOff(t *testing.T) {
	const install = "msiexec.exe /i " + fakeMSIPath
	t.Run("an upgrade", func(t *testing.T) {
		m, calls := msiFixture(t, fakeInstaller{}, msiRun{exit: msiInstallSuspended}, msiRun{exe: "new"})
		if err := m.Apply(t.Context(), fakeMSIPath); err != nil {
			t.Fatalf("Apply = %v", err)
		}
		if len(*calls) != 2 || !strings.HasPrefix((*calls)[1], install) || installedExe(t, m) != "new" {
			t.Errorf("runs = %q", *calls)
		}
	})
	t.Run("a removal, and another package is on record then", func(t *testing.T) {
		m, calls := msiFixture(t, fakeInstaller{}, msiRun{exit: msiInstallSuspended}, msiRun{}, msiRun{exe: "previous"})
		m.installer = changingInstaller{lists: &[][]string{{"{ONE}"}, {"{TWO}"}}}
		if err := m.Reapply(t.Context(), fakeMSIPath); err != nil {
			t.Fatalf("Reapply = %v", err)
		}
		if len(*calls) != 3 || !strings.HasPrefix((*calls)[1], "msiexec.exe /x {TWO} ") || !strings.HasPrefix((*calls)[2], install) {
			t.Errorf("runs = %q", *calls)
		}
	})
	t.Run("a second time is an error, and what is there runs on", func(t *testing.T) {
		m, calls := msiFixture(t, fakeInstaller{}, msiRun{exit: msiInstallSuspended}, msiRun{exit: msiInstallSuspended})
		service := &watchedService{exe: m.exe, running: true}
		m.service = service
		u := &Updater{Method: m, GOARCH: "amd64", Verifier: anyPackage{}, place: t.TempDir()}
		err := u.reinstall(t.Context(), t.TempDir(), "1.3.0", m.Apply)
		if err == nil || !strings.Contains(err.Error(), "1604") || len(*calls) != 2 {
			t.Errorf("reinstall = %v after %q", err, *calls)
		}
		if !service.running || service.ranWithout || installedExe(t, m) != "old" {
			t.Errorf("the service is left as %+v", *service)
		}
	})
}

// An installation that was cut off is undone first, and that puts another package on
// record. Only a failure tells it, and only if the record could be read both times.
func TestMSITellsAnInstallationThatWindowsUndidFirst(t *testing.T) {
	const fails = 1603
	one, two := []string{"{ONE}"}, []string{"{TWO}"}
	for name, tc := range map[string]struct {
		lists  [][]string // nil for one that cannot be read
		runs   []msiRun
		undone bool
	}{
		"another one is on record": {[][]string{one, two}, []msiRun{{exit: fails}}, true},
		"one is on record again":   {[][]string{{}, two}, []msiRun{{exit: fails}}, true},
		"the same one":             {[][]string{one, one}, []msiRun{{exit: fails}}, false},
		"not read before":          {[][]string{nil, two}, []msiRun{{exit: fails}}, false},
		"not read after":           {[][]string{one, nil}, []msiRun{{exit: fails}}, false},
		"after 1604":               {[][]string{{}, one, one, one}, []msiRun{{exit: msiInstallSuspended}, {exit: fails}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			m, calls := msiFixture(t, fakeInstaller{}, tc.runs...)
			lists := append([][]string{{}}, tc.lists...) // the first look is for the file's name
			m.installer = changingInstaller{lists: &lists}
			err := m.Apply(t.Context(), fakeMSIPath)
			if err == nil || errors.Is(err, errEarlierUndone) != tc.undone || !strings.Contains(err.Error(), "1603") {
				t.Errorf("Apply = %v, want it to tell the undoing: %t", err, tc.undone)
			}
			if len(*calls) != len(tc.runs) {
				t.Errorf("runs = %q, want %d", *calls, len(tc.runs))
			}
		})
	}
	t.Run("not by a removal of its own", func(t *testing.T) {
		m, _ := msiFixture(t, fakeInstaller{}, msiRun{}, msiRun{exit: fails})
		m.installer = changingInstaller{lists: &[][]string{one, {}, {}}}
		if err := m.Reapply(t.Context(), fakeMSIPath); err == nil || errors.Is(err, errEarlierUndone) {
			t.Errorf("Reapply = %v", err)
		}
	})
}

// watchedService is a service that notes whether it was started without a program.
type watchedService struct {
	serviceController

	exe                 string
	running, ranWithout bool
}

func (s *watchedService) Stop(context.Context) error { s.running = false; return nil }
func (s *watchedService) Start(context.Context) error {
	s.running, s.ranWithout = true, !exists(s.exe)
	return nil
}
func (*watchedService) HeldOff() (bool, error)                  { return false, nil }
func (*watchedService) Tidy() error                             { return nil }
func (*watchedService) Release(context.Context) error           { return nil }
func (s *watchedService) StopForGood(ctx context.Context) error { return s.Stop(ctx) }
func (*watchedService) Say(func(string)) func(string)           { return nil }

type anyPackage struct{ Fetcher }

func (anyPackage) Verify(string, string, string) error { return nil }

// Until the package is on, a record says which program belongs there. Undoing the
// update moves the newer one aside, and the record keeps naming the older one, and
// the firewall rule as it was before the first package went.
func TestMSIRecordsTheProgramUntilTheUpdateIsOver(t *testing.T) {
	for _, firewall := range []bool{false, true} {
		m, calls := msiFixture(t, fakeInstaller{installed: []string{fakeProductCode}, properties: previousRelease, firewall: firewall},
			msiRun{exe: "new"}, msiRun{}, msiRun{exe: "previous"})
		want := programRecord{Version: "1.2.0", Firewall: firewall}
		if err := m.Apply(t.Context(), fakeMSIPath); err != nil {
			t.Fatal(err)
		}
		if got, found, err := readProgramRecord(m.exe); got != want || !found || err != nil {
			t.Fatalf("record = %+v, %v (%v), want %+v", got, found, err, want)
		}
		m.running = "1.3.0" // another run of the verb undoes it, after a start
		m.installer = fakeInstaller{installed: []string{fakeProductCode}, properties: previousRelease, firewall: !firewall}
		if err := m.Reapply(t.Context(), fakeMSIPath); err != nil {
			t.Fatal(err)
		}
		if got, _, err := readProgramRecord(m.exe); got != want || err != nil {
			t.Errorf("record while undoing = %+v (%v), want %+v", got, err, want)
		}
		if old, err := os.ReadFile(m.exe + ".old"); err != nil || string(old) != "old" {
			t.Errorf("the recorded program is %q (%v)", old, err)
		}
		if last := (*calls)[2]; strings.Contains(last, " FIREWALL=1") != firewall {
			t.Errorf("firewall was %v, and the package went on with %q", firewall, last)
		}
		if !m.HasService() {
			t.Error("a removed service counts as none while the update is unfinished")
		}
		if err := m.ForgetProgram(); err != nil {
			t.Fatal(err)
		}
		removeOldBinaries(m.exe)
		if left, err := filepath.Glob(m.exe + ".old*"); err != nil || len(left) != 0 || m.HasService() {
			t.Errorf("left once it is over: %v (%v)", left, err)
		}
	}
}

// The tasks start the kept program by its name, so an update does not begin while
// something else has that name.
func TestMSIWaitsForTheKeptName(t *testing.T) {
	m, calls := msiFixture(t, fakeInstaller{installed: []string{fakeProductCode}})
	if err := os.MkdirAll(filepath.Join(m.exe+".old", "in use"), 0o700); err != nil { // cannot be removed
		t.Fatal(err)
	}
	if err := m.Apply(t.Context(), fakeMSIPath); err == nil || !strings.Contains(err.Error(), "still in use") {
		t.Errorf("Apply = %v", err)
	}
	if installedExe(t, m) != "old" || len(*calls) != 0 || exists(programRecordPath(m.exe)) {
		t.Errorf("it began all the same: %q", *calls)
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

// Another installation can hold Windows Installer for longer than the updater waits.
func TestMSIThatNeverGetsItsTurn(t *testing.T) {
	busy := slices.Repeat([]msiRun{{exit: msiInstallAlreadyRunning}}, int(msiBusyTimeout/msiBusyPoll)+3)
	for name, tc := range map[string]struct {
		runs     []msiRun
		install  func(context.Context, msiMethod) error
		notBegun bool
	}{
		"an upgrade":       {busy, func(ctx context.Context, m msiMethod) error { return m.Apply(ctx, fakeMSIPath) }, true},
		"a replacement":    {busy, func(ctx context.Context, m msiMethod) error { return m.Reapply(ctx, fakeMSIPath) }, true},
		"after an undoing": {append([]msiRun{{exit: msiInstallSuspended}}, busy...), func(ctx context.Context, m msiMethod) error { return m.Apply(ctx, fakeMSIPath) }, false},
		"half of it was":   {append([]msiRun{{}}, busy...), func(ctx context.Context, m msiMethod) error { return m.Reapply(ctx, fakeMSIPath) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pkg := fakeInstaller{installed: []string{"{1}"}, properties: map[string]string{"VersionString": "1.2.0"}}
				m, _ := msiFixture(t, pkg, tc.runs...)
				err := tc.install(t.Context(), m)
				if err == nil || errors.Is(err, errInstallerAtWork) != tc.notBegun || !strings.Contains(err.Error(), "1618") {
					t.Errorf("it ends with %v; want one that has not begun: %t", err, tc.notBegun)
				}
				if got, readErr := os.ReadFile(m.exe); readErr != nil || string(got) != "old" {
					t.Errorf("the program is %q, %v", got, readErr)
				}
			})
		})
	}
}

// The other installation can be one of the same product. Then its program is there, and its
// package is on record.
func TestMSIThatNeverGetsItsTurnBesideItsOwnProduct(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _ := msiFixture(t, fakeInstaller{})
		m.installer = changingInstaller{lists: &[][]string{{}, {"{ONE}"}, {"{TWO}"}}}
		m.run = func(context.Context, string, ...string) ([]byte, error) {
			if err := os.WriteFile(m.exe, []byte("theirs"), 0o600); err != nil {
				t.Error(err)
			}
			return nil, exitError(t, msiInstallAlreadyRunning)
		}
		err := m.Apply(t.Context(), fakeMSIPath)
		if !errors.Is(err, errInstallerAtWork) || !errors.Is(err, errEarlierUndone) {
			t.Errorf("Apply = %v", err)
		}
		if installedExe(t, m) != "theirs" {
			t.Errorf("the program is %q", installedExe(t, m))
		}
	})
}

// Without its program the service cannot be started again, so that is no update that waits.
func TestMSIThatNeverGetsItsTurnAndLosesTheProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pkg := fakeInstaller{installed: []string{"{1}"}, properties: map[string]string{"VersionString": "1.2.0"}}
		m, _ := msiFixture(t, pkg)
		m.run = func(context.Context, string, ...string) ([]byte, error) {
			aside, err := filepath.Glob(m.exe + ".old")
			for _, path := range aside {
				err = errors.Join(err, os.Remove(path))
			}
			if err != nil {
				t.Error(err)
			}
			return nil, exitError(t, msiInstallAlreadyRunning)
		}
		if err := m.Apply(t.Context(), fakeMSIPath); err == nil || errors.Is(err, errInstallerAtWork) || !strings.Contains(err.Error(), "installed no") {
			t.Errorf("it ends with %v", err)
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
