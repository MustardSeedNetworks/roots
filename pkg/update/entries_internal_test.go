// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// twoEntries is a computer whose Windows Installer has several releases on record.
type twoEntries struct {
	releases map[string]string // the version of each product code
	outside  []string
	running  bool
	// environment is what the service is registered with.
	environment []string
	calls       []string
	// remove is what a removal does besides, and exit how it ends.
	remove func()
	exit   int
	broken bool // no package can be installed
	stays  bool // the service does not start again
	// down is a service that somebody has stopped.
	down bool
	// stopped is called once the service is down.
	stopped func()
	// staysUp is a service that does not stop.
	staysUp bool
	// undone is what comes back on record once Windows undoes the run that was cut off.
	undone map[string]string
	// intact is what is there outside the product's folder at first.
	intact []string
}

const ownCode, otherCode = "{OWN}", "{OTHER}"

type entriesInstaller struct{ *twoEntries }

func (entriesInstaller) Command() (string, error) { return "msiexec.exe", nil }
func (i entriesInstaller) Installed() ([]string, error) {
	return slices.Sorted(maps.Keys(i.releases)), nil
}
func (entriesInstaller) FirewallRule() (bool, error) { return true, nil }
func (entriesInstaller) Local(string) (bool, error)  { return true, nil }
func (entriesInstaller) Working() (bool, error)      { return false, nil }
func (i entriesInstaller) Parts(string, string) ([]string, error) {
	return slices.Clone(i.outside), nil
}
func (i entriesInstaller) Property(code, name string) (string, error) {
	version, ok := i.releases[code]
	if !ok {
		return "", errors.New("unknown product " + code)
	}
	if name == "InstalledProductName" {
		return "Widget", nil
	}
	if name == "PackageName" {
		return "widget-" + version + "-windows-amd64.msi", nil
	}
	return version, nil
}

type entriesService struct {
	host  *twoEntries
	saved []string
}

func (*entriesService) Installed() bool { return true }
func (s *entriesService) Stop(context.Context) error {
	if s.host.staysUp {
		return errors.New("it does not stop")
	}
	if s.saved == nil {
		s.saved = s.host.environment
	}
	s.host.running = false
	if s.host.stopped != nil {
		s.host.stopped()
	}
	return nil
}

func (s *entriesService) Start(context.Context) error {
	if s.host.stays {
		return errors.New("it does not start")
	}
	if s.saved != nil {
		s.host.environment = s.saved
	}
	s.host.running = true
	return nil
}
func (s *entriesService) Down() (bool, error)                   { return s.host.down, nil }
func (*entriesService) HeldOff() (bool, error)                  { return false, nil }
func (*entriesService) Tidy() error                             { return nil }
func (*entriesService) Release(context.Context) error           { return nil }
func (s *entriesService) StopForGood(ctx context.Context) error { return s.Stop(ctx) }
func (*entriesService) Say(func(string)) func(string)           { return nil }
func (s *entriesService) Environment() []string                 { return s.saved }
func (s *entriesService) Resume(environment []string)           { s.saved = environment }

// entriesFixture is 1.2.0 installed, running and on record beside 1.3.0, after an
// update to that was cut off and undone.
func entriesFixture(t *testing.T) (*Updater, msiMethod, *twoEntries) {
	t.Helper()
	host := &twoEntries{
		releases:    map[string]string{ownCode: "1.2.0", otherCode: "1.3.0"},
		intact:      []string{"scheduled task Widget Update", firewallPart, certificatePart},
		running:     true,
		environment: []string{"WIDGET_DATA=D:\\widget"},
	}
	host.outside = slices.Clone(host.intact)
	exe := filepath.Join(t.TempDir(), "widget.exe")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = copyProgram(self, exe); err != nil { // for its mode
		t.Fatal(err)
	}
	put(t, exe, string(program(t, "1.2.0")))
	m := msiMethod{installer: entriesInstaller{host}, windowsMethod: windowsMethod{name: "widget", exe: exe, service: &entriesService{host: host}}}
	m.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		host.calls = append(host.calls, strings.Join(args, " "))
		if host.running {
			t.Errorf("the service runs during %q", args)
		}
		if host.undone != nil {
			maps.Copy(host.releases, host.undone)
			host.undone = nil
			return nil, exitError(t, msiInstallSuspended)
		}
		if args[0] == "/i" && host.broken {
			return nil, errors.New("the package cannot be installed")
		}
		if args[0] == "/i" {
			host.releases[ownCode] = "1.2.0"
			host.outside = slices.Clone(host.intact)
			return nil, nil
		}
		if err := exitError(t, host.exit); err != nil {
			return nil, err
		}
		delete(host.releases, args[1])
		if host.remove != nil {
			host.remove()
		}
		return nil, nil
	}
	c, _, _ := testCLI(t, filepath.Join(t.TempDir(), "data"))
	u, err := lookAt(c.Product, c.DataDir, "1.2.0", c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(u.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	u.Method, u.GOARCH, u.Verifier = m, "amd64", keptPackages{}
	u.Health = func(context.Context, string) error {
		if !host.running {
			return errors.New("it does not run")
		}
		return nil
	}
	return u, m, host
}

// keptPackages accepts a package that is there.
type keptPackages struct{ Fetcher }

func (keptPackages) Verify(_, dir, asset string) error {
	_, err := os.Stat(filepath.Join(dir, asset))
	return err
}

func putPackage(t *testing.T, dir string) string {
	t.Helper()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "widget-1.2.0-windows-amd64.msi")
	put(t, path, "package")
	return path
}

// keepPackage puts the package of 1.2.0 where an attempt that ended leaves it.
func keepPackage(t *testing.T, u *Updater) {
	t.Helper()
	work, err := u.stagingDir(attempt{})
	if err != nil {
		t.Fatal(err)
	}
	putPackage(t, filepath.Join(work, "1.2.0"))
	private, err := u.ownRunningDir()
	if err != nil {
		t.Fatal(err)
	}
	if err = private.Close(); err != nil {
		t.Fatal(err)
	}
	u.keepForRepair(t.Context(), u.log(), filepath.Join(work, "1.2.0"), "1.2.0")
	if err = os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
}

const removesOther = "/x " + otherCode + " /qn /norestart REBOOT=ReallySuppress UPGRADINGPRODUCTCODE=" + otherCode + " UPDATER=1"

func TestRemoveOtherEntries(t *testing.T) {
	u, m, host := entriesFixture(t)
	keepPackage(t, u)
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil {
		t.Fatalf("removeOtherEntries = %v", err)
	}
	if !slices.Equal(host.calls, []string{removesOther}) || !host.running {
		t.Errorf("ran %q, and the service runs: %v", host.calls, host.running)
	}
	if left, err := os.ReadDir(u.runningDir()); err != nil || len(left) != 1 || left[0].Name() != runningLockName {
		t.Errorf("left in the updater's folder: %v (%v)", left, err)
	}
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil || len(host.calls) != 1 {
		t.Errorf("with one entry: %v after %q", err, host.calls)
	}
}

// After an update the installed release's package is part of the rollback point.
func TestRemoveOtherEntriesWithTheRollbackPoint(t *testing.T) {
	u, m, host := entriesFixture(t)
	if err := makePrivateDir(u.rollbackDir(), u.DataDirTrust); err != nil {
		t.Fatal(err)
	}
	path := putPackage(t, filepath.Join(u.rollbackDir(), nextName))
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil || len(host.releases) != 1 {
		t.Errorf("removeOtherEntries = %v, on record: %v", err, host.releases)
	}
	if !exists(path) {
		t.Error("the rollback point has lost its package")
	}
}

func TestOtherEntriesStay(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Updater, *twoEntries){
		"while an update is unfinished": func(t *testing.T, u *Updater, _ *twoEntries) {
			keepPackage(t, u)
			put(t, filepath.Join(staging(t, u), attemptName), `{"from":"1.2.0","to":"1.3.0"}`)
		},
		"while a run is active": func(t *testing.T, u *Updater, _ *twoEntries) {
			keepPackage(t, u)
			unlock, err := NewRunGuard(u.DataDir).Acquire()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(unlock)
		},
		"without the installed release's package": func(*testing.T, *Updater, *twoEntries) {},
		"if the installed release is not healthy": func(t *testing.T, u *Updater, _ *twoEntries) {
			keepPackage(t, u)
			u.Health = func(context.Context, string) error { return errors.New("no answer") }
		},
		"if the installed release is not on record": func(t *testing.T, u *Updater, host *twoEntries) {
			keepPackage(t, u)
			host.releases[ownCode] = "1.1.0"
		},
	} {
		t.Run(name, func(t *testing.T) {
			u, m, host := entriesFixture(t)
			change(t, u, host)
			err := u.removeOtherEntries(t.Context(), m, "1.2.0")
			if waits := strings.HasPrefix(name, "while"); (err == nil) != waits {
				t.Errorf("removeOtherEntries = %v", err)
			}
			if len(host.calls) != 0 || !host.running || len(host.releases) != 2 {
				t.Errorf("it ran %q, the service runs: %v", host.calls, host.running)
			}
		})
	}
}

func TestRemovingAnEntryRepairsWhatWentWithIt(t *testing.T) {
	for name, tt := range map[string]struct {
		lost  int
		wants string
	}{
		"the task":        {0, "FIREWALL=1 TRUSTCERT=0 OPENSETUP=0"},
		"the rule":        {1, "FIREWALL=1 TRUSTCERT=0 OPENSETUP=0 REINSTALL=ALL"},
		"the certificate": {2, "FIREWALL=1 TRUSTCERT=1 OPENSETUP=0"},
	} {
		t.Run(name, func(t *testing.T) {
			u, m, host := entriesFixture(t)
			keepPackage(t, u)
			host.remove = func() { host.outside = slices.Delete(host.outside, tt.lost, tt.lost+1) }
			if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil {
				t.Fatalf("removeOtherEntries = %v", err)
			}
			if len(host.calls) != 2 || !strings.HasPrefix(host.calls[1], "/i ") ||
				!strings.HasSuffix(host.calls[1], tt.wants+" UPDATER=1") || !host.running {
				t.Errorf("ran %q, and the service runs: %v", host.calls, host.running)
			}
		})
	}
}

// The next run tries again, so the package has to be there still.
func TestAnEntryThatCannotBeRemoved(t *testing.T) {
	u, m, host := entriesFixture(t)
	keepPackage(t, u)
	host.exit = msiInstallSuspended
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err == nil || !host.running {
		t.Errorf("removeOtherEntries = %v, and the service runs: %v", err, host.running)
	}
	host.exit = 0
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil || len(host.releases) != 1 {
		t.Errorf("the next run: %v, on record: %v", err, host.releases)
	}
}

// Windows records the firewall choice of a package, not whether the rule is there still.
func TestTheRepairLeavesAClosedFirewallClosed(t *testing.T) {
	u, m, host := entriesFixture(t)
	keepPackage(t, u)
	host.outside = slices.DeleteFunc(host.outside, func(part string) bool { return part == firewallPart })
	host.remove = func() { host.outside = nil }
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil {
		t.Fatalf("removeOtherEntries = %v", err)
	}
	if len(host.calls) != 2 || !strings.HasSuffix(host.calls[1], "FIREWALL=0 TRUSTCERT=1 OPENSETUP=0 UPDATER=1") {
		t.Errorf("ran %q", host.calls)
	}
}

// What the removal took is known only from its record once the other entry is gone.
func TestTheNextRunFinishesTheRepair(t *testing.T) {
	for name, cut := range map[string]bool{"after a repair that failed": false, "after a cut": true} {
		t.Run(name, func(t *testing.T) {
			u, m, host := entriesFixture(t)
			keepPackage(t, u)
			settings := slices.Clone(host.environment)
			host.remove = func() {
				host.outside, host.environment = nil, nil
				if cut {
					panic("cut")
				}
			}
			host.broken = true
			func() {
				defer func() { _ = recover() }()
				if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err == nil {
					t.Error("removeOtherEntries said nothing of what is missing")
				}
			}()
			if len(host.releases) != 1 {
				t.Fatalf("on record: %v", host.releases)
			}
			host.broken, host.environment, host.running = false, nil, false
			m.service = &entriesService{host: host}
			again, err := lookAt(u.Product, u.DataDir, u.Running, u.DataDirTrust)
			if err != nil {
				t.Fatal(err)
			}
			again.Method, again.GOARCH, again.Verifier, again.Health = m, u.GOARCH, u.Verifier, u.Health
			if err = again.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil {
				t.Fatalf("the next run: %v", err)
			}
			if !slices.Equal(host.outside, host.intact) || !slices.Equal(host.environment, settings) || !host.running {
				t.Errorf("there is %q with the settings %q, and the service runs: %v", host.outside, host.environment, host.running)
			}
			if left, err := os.ReadDir(u.runningDir()); err != nil || len(left) != 1 {
				t.Errorf("left in the updater's folder: %v (%v)", left, err)
			}
		})
	}
}

func TestAnUnhealthyProductAfterTheRemovalIsLogged(t *testing.T) {
	u, m, host := entriesFixture(t)
	keepPackage(t, u)
	var logged bytes.Buffer
	u.Log = slog.New(slog.NewTextHandler(&logged, nil))
	host.stays = true
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err == nil || !strings.Contains(logged.String(), "update.unhealthy_after_removal") {
		t.Errorf("removeOtherEntries = %v, logged:\n%s", err, &logged)
	}
}

func TestTheRemovalStopsAfterThreeTries(t *testing.T) {
	u, m, host := entriesFixture(t)
	var logged bytes.Buffer
	u.Log = slog.New(slog.NewTextHandler(&logged, nil))
	keepPackage(t, u)
	host.remove, host.broken = func() { host.outside = nil }, true
	for try := range 5 {
		err := u.removeOtherEntries(t.Context(), m, "1.2.0")
		if failed := try < maxRemovalTries-1; (err != nil) != failed || !host.running {
			t.Errorf("run %d: %v, and the service runs: %v", try+1, err, host.running)
		}
	}
	if tries := len(host.calls); tries != 1+maxRemovalTries {
		t.Errorf("Windows Installer ran %d times: %q", tries, host.calls)
	}
	if said := strings.Count(logged.String(), "update.other_entry_given_up"); said != 1 ||
		!strings.Contains(logged.String(), "Install the package of Widget 1.2.0 again") || !strings.Contains(logged.String(), firewallPart) {
		t.Errorf("it gave up %d times:\n%s", said, &logged)
	}
	// Then someone does.
	host.outside = slices.Clone(host.intact)
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil {
		t.Error(err)
	}
	if left, err := os.ReadDir(u.runningDir()); err != nil || len(left) != 1 || len(host.calls) != 1+maxRemovalTries {
		t.Errorf("left in the updater's folder: %v (%v), after %q", left, err, host.calls)
	}
}

// Windows Installer undoes the removal at its next run, and not before.
func TestARemovalThatWasCutOffIsUndoneAndDoneAgain(t *testing.T) {
	u, m, host := entriesFixture(t)
	keepPackage(t, u)
	host.remove = func() { host.undone = map[string]string{otherCode: "1.3.0"}; panic("cut") }
	func() {
		defer func() { _ = recover() }()
		_ = u.removeOtherEntries(t.Context(), m, "1.2.0")
	}()
	host.remove = nil
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil {
		t.Fatalf("the next run: %v", err)
	}
	if host.undone != nil || !maps.Equal(host.releases, map[string]string{ownCode: "1.2.0"}) || !host.running {
		t.Errorf("still to be undone %v, on record %v, and the service runs: %v", host.undone, host.releases, host.running)
	}
}

func TestTheNextRunBringsTheInstalledReleasesEntryBack(t *testing.T) {
	u, m, host := entriesFixture(t)
	keepPackage(t, u)
	host.remove = func() { clear(host.releases); panic("cut") }
	func() {
		defer func() { _ = recover() }()
		_ = u.removeOtherEntries(t.Context(), m, "1.2.0")
	}()
	host.remove = nil
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil || !maps.Equal(host.releases, map[string]string{ownCode: "1.2.0"}) {
		t.Errorf("the next run: %v, on record: %v", err, host.releases)
	}
}

func TestGivingUpAfterACutLeavesTheProductRunning(t *testing.T) {
	u, m, host := entriesFixture(t)
	var logged bytes.Buffer
	u.Log = slog.New(slog.NewTextHandler(&logged, nil))
	keepPackage(t, u)
	settings := slices.Clone(host.environment)
	host.remove = func() {
		host.outside, host.environment, host.undone = nil, nil, map[string]string{otherCode: "1.3.0"}
		panic("cut")
	}
	for range maxRemovalTries {
		func() {
			defer func() { _ = recover() }()
			_ = u.removeOtherEntries(t.Context(), m, "1.2.0")
		}()
	}
	if host.running || host.environment != nil {
		t.Fatalf("after the cut the service runs: %v, with %q", host.running, host.environment)
	}
	calls := len(host.calls)
	m.service = &entriesService{host: host} // the next run is another process
	u.Method = m
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil {
		t.Fatal(err)
	}
	if !host.running || !slices.Equal(host.environment, settings) || len(host.calls) != calls {
		t.Errorf("the service runs: %v, with %q, after %q", host.running, host.environment, host.calls[calls:])
	}
	if !strings.Contains(logged.String(), "update.other_entry_given_up") || strings.Contains(logged.String(), "does not run as it should. Install") {
		t.Errorf("logged:\n%s", &logged)
	}
}

func TestGivingUpNamesAServiceThatStaysDown(t *testing.T) {
	u, m, host := entriesFixture(t)
	var logged bytes.Buffer
	u.Log = slog.New(slog.NewTextHandler(&logged, nil))
	keepPackage(t, u)
	if err := u.saveRemoval(&entryRemoval{Version: "1.2.0", Name: "Widget", Parts: host.intact, Tries: maxRemovalTries, Running: true}); err != nil {
		t.Fatal(err)
	}
	host.running, host.stays = false, true
	for range 2 {
		if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Count(logged.String(), "The service of Widget does not run as it should. Install the package") != 1 {
		t.Errorf("logged:\n%s", &logged)
	}
}

func TestRemoveOtherEntriesWithoutAService(t *testing.T) {
	u, m, host := entriesFixture(t)
	keepPackage(t, u)
	m.service, u.Health = nil, func(context.Context, string) error { return nil } // the program's own answer
	u.Method, host.running = m, false
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil || len(host.releases) != 1 {
		t.Errorf("removeOtherEntries = %v, on record: %v", err, host.releases)
	}
}

func TestAStoppedServiceKeepsTheOtherEntry(t *testing.T) {
	u, m, host := entriesFixture(t)
	keepPackage(t, u)
	host.running, host.down = false, true
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil || host.running || len(host.calls) != 0 {
		t.Errorf("removeOtherEntries = %v, runs: %v, calls %q", err, host.running, host.calls)
	}
	// A try that was cut off left it stopped, or one whose service ended again.
	for _, cut := range []bool{true, false} {
		u, m, host = entriesFixture(t)
		keepPackage(t, u)
		host.running, host.down = false, true
		if err := u.saveRemoval(&entryRemoval{Version: "1.2.0", Name: "Widget", Tries: 1, Running: cut}); err != nil {
			t.Fatal(err)
		}
		if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil || !host.running || len(host.releases) != 1 {
			t.Errorf("after a try, cut off: %v: %v, runs: %v, on record: %v", cut, err, host.running, host.releases)
		}
	}
}

func TestAServiceThatDoesNotStopLeavesNothingToUndo(t *testing.T) {
	u, m, host := entriesFixture(t)
	keepPackage(t, u)
	host.staysUp = true
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err == nil {
		t.Error("removeOtherEntries said nothing")
	}
	if begun, err := u.begunRemoval("1.2.0"); err != nil || begun == nil || begun.Running || begun.Tries != 1 {
		t.Errorf("the record is %+v (%v)", begun, err)
	}
	host.staysUp = false
	if err := u.removeOtherEntries(t.Context(), m, "1.2.0"); err != nil || !slices.Equal(host.calls, []string{removesOther}) {
		t.Errorf("the next run: %v after %q", err, host.calls)
	}
}

func TestAPackageThatCannotBeKeptLeavesTheOneThatIs(t *testing.T) {
	u, _, _ := entriesFixture(t)
	keepPackage(t, u)
	next := filepath.Join(u.runningDir(), repairName+".new")
	if err := os.WriteFile(next, nil, 0o600); err != nil { // what a cut left goes
		t.Fatal(err)
	}
	keepPackage(t, u)
	kept, err := os.ReadDir(filepath.Join(u.runningDir(), repairName))
	if err != nil || len(kept) != 1 || exists(next) {
		t.Errorf("kept %v (%v), and what a cut left is there: %v", kept, err, exists(next))
	}
}

// The next try to remove the entry is at night. A service that does not start again is not
// left for that: the repeated run starts it, with its environment.
func TestAStartThatFailsAtARemovalIsLeftForTheRepeatedRun(t *testing.T) {
	cut := &entryRemoval{Version: "1.2.0", Name: "Widget", Tries: 1, Running: true}
	last := &entryRemoval{Version: "1.2.0", Name: "Widget", Tries: maxRemovalTries}
	for name, tt := range map[string]struct {
		begun  *entryRemoval
		change func(*Updater, *twoEntries)
	}{
		"it did not stop": {change: func(_ *Updater, host *twoEntries) {
			host.stopped, host.staysUp = nil, true
		}},
		"its environment could not be saved": {change: func(u *Updater, host *twoEntries) {
			host.stopped = func() {
				if err := os.MkdirAll(filepath.Join(u.runningDir(), serviceName, "in the way"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
		}},
		"the removal that was cut off could not be undone": {begun: cut, change: func(_ *Updater, host *twoEntries) { host.broken = true }},
		"after the removal":  {},
		"after the last try": {begun: last},
	} {
		t.Run(name, func(t *testing.T) {
			u, m, host := entriesFixture(t)
			keepPackage(t, u)
			settings := slices.Clone(host.environment)
			host.stays = true
			if tt.begun != nil {
				begun := *tt.begun
				begun.Parts = host.intact
				if err := u.saveRemoval(&begun); err != nil {
					t.Fatal(err)
				}
				host.running = false
			}
			if tt.change != nil {
				tt.change(u, host)
			}
			err := u.removeOtherEntries(t.Context(), m, "1.2.0")
			if !u.leftToStart() || exists(u.stoppedNote()) {
				t.Fatalf("removeOtherEntries = %v; nothing says that the service is to be started", err)
			}
			host.running, host.stays, host.staysUp = false, false, false
			if info, statErr := os.Lstat(filepath.Join(u.runningDir(), serviceName)); statErr == nil && info.Mode().IsRegular() {
				host.environment = nil // the package can have taken it
			}
			m.service = &entriesService{host: host} // the next run is another process
			u.Method = m
			u.clearDisposable(t.Context(), u.startStopped)
			if !host.running || !slices.Equal(host.environment, settings) || u.leftToStart() {
				t.Errorf("the service runs: %v, with %q", host.running, host.environment)
			}
		})
	}
}
