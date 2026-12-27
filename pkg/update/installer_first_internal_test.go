// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

func installing(t *testing.T, at func() bool) {
	t.Helper()
	askInstaller = func() (bool, error) { return at(), nil }
	t.Cleanup(func() { askInstaller = nil })
}

// Whatever is to be finished waits for an installer, which may be replacing the program.
func TestACutUpdateWaitsForAnInstaller(t *testing.T) {
	for name, finish := range map[string]Args{"the repeated run": {Settle: true}, "the nightly run": {Scheduled: true}} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"off"}`)
			c, out, logged := testCLI(t, dataDir)
			cutOff(t, &c, dataDir, "1.3.0", nil)
			if err := SaveStatus(dataDir, Status{At: time.Now().Add(-time.Hour), Outcome: OutcomeUnsettled, From: "1.2.0", To: "1.3.0"}); err != nil {
				t.Fatal(err)
			}
			build, atWork := c.updater, true
			installing(t, func() bool { return atWork })
			c.updater = func(ctx context.Context, source string) (*Updater, error) {
				if atWork {
					t.Error("an updater was built")
				}
				return build(ctx, source)
			}
			for range settleSoon + 1 {
				for _, args := range []Args{{Settle: true}, {Scheduled: true}} {
					if err := c.Run(t.Context(), args); err != nil || out.Len() != 0 {
						t.Fatalf("%+v: Run = %v, output %q; want neither", args, err, out)
					}
				}
			}
			if lines := strings.Count(logged.String(), "\n"); lines != 1 {
				t.Errorf("%d lines are logged, want one:\n%s", lines, logged)
			}
			if err := c.Run(t.Context(), Args{}); err == nil || !strings.Contains(err.Error(), "Windows Installer is at work") {
				t.Errorf("by hand: Run = %v, want why not", err)
			}
			st, _, err := LoadStatus(dataDir)
			if why, waits := st.Waiting(); err != nil || !waits || !strings.Contains(why, "Windows Installer is at work") || st.CutShort(time.Now()) {
				t.Errorf("status %+v, %v; want the wait", st, err)
			}
			atWork = false
			if err = c.Run(t.Context(), finish); err != nil || c.unfinished() {
				t.Errorf("after the installer: Run = %v, still unfinished: %v", err, c.unfinished())
			}
		})
	}
}

// Installers run often, and so does this: it must not leave a trace each time.
func TestARepeatedRunWithNothingToDoLeavesNoTrace(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"automatic"}`)
	c, out, logged := testCLI(t, dataDir)
	c.updater = func(context.Context, string) (*Updater, error) { return nil, errors.New("not needed") }
	atWork := false
	installing(t, func() bool { return atWork })
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
		t.Fatal(err) // the first after the start of the computer
	}
	logged.Reset()
	u, err := lookAt(c.Product, dataDir, c.Running, c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	files := func() (all []string) {
		for _, dir := range []string{dataDir, u.runningDir()} {
			err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := entry.Info()
				if err == nil {
					all = append(all, path+" "+info.ModTime().String())
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return all
	}
	before := strings.Join(files(), "\n")
	for _, atWork = range []bool{true, false, true} {
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
			t.Error(err)
		}
	}
	if after := strings.Join(files(), "\n"); after != before || out.Len()+logged.Len() != 0 {
		t.Errorf("written: before\n%s\nafter\n%s\noutput %q, log %q", before, after, out, logged)
	}
}

// The run that found it can have been ended in the middle.
func TestACutUpgradeByHandIsLookedForAgain(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	c, _, _ := testCLI(t, dataDir)
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
		t.Fatal(err)
	}
	if !c.nothingToSettle(t.Context()) {
		t.Fatal("there is something to do after the first run, so this test shows nothing")
	}
	left := true
	leftUpgrade = func(service string) bool { return left && service == c.Product.WindowsService }
	t.Cleanup(func() { leftUpgrade = nil })
	service, err := instance.Acquire(c.LockDir) // which runs meanwhile
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Release() }()
	for range 2 {
		if c.nothingToSettle(t.Context()) {
			t.Error("the last step of the upgrade is still owed, and the run ends")
		}
	}
	left = false
	c.nothingToSettle(t.Context())
	if !c.nothingToSettle(t.Context()) {
		t.Error("it is done, and the runs go on")
	}
}

// The run that had begun with the request was ended, and so was the one that a repeated run
// starts for it.
func TestARequestWhoseRunWasEndedStartsTheUpdater(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"check"}`)
	c, _, logged := testCLI(t, dataDir)
	started := 0
	c.updater = func(context.Context, string) (*Updater, error) {
		return &Updater{
			Product: c.Product, Verifier: plainInstall{}, Source: latestSource{tag: "v1.3.0"}, Method: plainInstall{},
			DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running,
		}, nil
	}
	c.startUpdater = func(context.Context) error { started++; return nil }
	installing(t, func() bool { return false })
	req := Request{Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: time.Now().UTC(), By: "admin"}
	if err := SaveRequest(dataDir, req); err != nil {
		t.Fatal(err)
	}
	if err := c.raiseWaiting(t.Context()); err != nil || started != 0 {
		t.Fatalf("no run has begun with it: %v, started %d times", err, started)
	}
	u, err := lookAt(c.Product, dataDir, c.Running, c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	u.answers = &req
	if err = u.countTry(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = c.raiseWaiting(t.Context()); err != nil || started != 1 {
		t.Errorf("after the run was ended: %v, started %d times\n%s", err, started, logged)
	}
	// Raising it changes its time, and it is still the one that is counted.
	if now, found, err := PendingRequest(dataDir); err != nil || !found || u.tries(now) != 1 {
		t.Errorf("the request is %+v, %t, %v, begun %d times", now, found, err, u.tries(now))
	}
}

// Windows tells nobody that the request was written.
func TestARequestThatWaitedForAnInstallerStartsTheUpdater(t *testing.T) {
	for name, tc := range map[string]struct {
		settings string
		waits    bool
	}{
		"updates are on":  {settings: `{"mode":"check"}`, waits: true},
		"updates are off": {settings: `{"mode":"off"}`},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"check"}`)
			c, _, logged := testCLI(t, dataDir)
			var changed []string
			c.updater = func(context.Context, string) (*Updater, error) {
				return &Updater{
					Product: c.Product, Verifier: plainInstall{}, Source: latestSource{tag: "v1.3.0"}, Method: second{plainInstall{}, &changed},
					DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running,
				}, nil
			}
			atWork, started := true, 0
			installing(t, func() bool { return atWork })
			fail := errors.New("the task is off")
			c.startUpdater = func(context.Context) error { started++; return fail }
			req := Request{Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: time.Now().UTC(), By: "admin"}
			if err := SaveRequest(dataDir, req); err != nil {
				t.Fatal(err)
			}
			for _, args := range []Args{{Scheduled: true}, {Settle: true}, {Settle: true}} {
				if err := c.Run(t.Context(), args); err != nil {
					t.Fatalf("%+v: Run = %v", args, err)
				}
			}
			st, _, err := LoadStatus(dataDir)
			if err != nil || st.Outcome != OutcomePackagesBusy || !strings.Contains(st.Error, "Windows Installer is at work") || started != 0 {
				t.Fatalf("status %+v, %v, started %d times; want a request that waits", st, err, started)
			}
			// One that begins right after the run's first look.
			if _, over := c.hasWaited(t.Context()); over {
				t.Error("the request would be raised during the installation")
			}

			writeSettingsFile(t, dataDir, tc.settings)
			atWork = false
			for want := 1; want <= 2; want++ { // the first cannot start it
				if err = c.Run(t.Context(), Args{Settle: true}); err != nil || started != want {
					t.Errorf("after the installer: Run = %v, started %d times, want %d\n%s", err, started, want, logged)
				}
				fail = nil
			}
			if got, found, err := PendingRequest(dataDir); err != nil || !found || !got.same(req) {
				t.Errorf("the request is %+v, %v, %v", got, found, err)
			}
			if len(changed) != 0 {
				t.Errorf("the repeated run installed %v", changed)
			}
			// What the task that was started does.
			trigger, _, _, err := Due(dataDir, c.SetupComplete)
			if err != nil || (trigger == TriggerRequest) != tc.waits {
				t.Errorf("due is %q, %v; want the request: %v", trigger, err, tc.waits)
			}
		})
	}
}

// Each run says once that Windows gives no answer, the repeated ones do so once an hour.
func TestAnUnknownInstallerIsNotSaidAllTheTime(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"check"}`)
	c, _, logged := testCLI(t, dataDir)
	askInstaller = func() (bool, error) { return false, errors.New("no answer") }
	t.Cleanup(func() { askInstaller = nil })
	said := func(args Args) int {
		logged.Reset()
		if err := c.Run(t.Context(), args); err != nil {
			t.Errorf("%+v: Run = %v", args, err)
		}
		return strings.Count(logged.String(), "update.installer_unknown")
	}
	if got := said(Args{Scheduled: true}); got != 1 {
		t.Errorf("the nightly run says it %d times, want once", got)
	}
	for range 2 {
		now := onceAnHour()
		got := said(Args{Settle: true})
		if want := map[bool]int{true: 1}[now]; got != want && now == onceAnHour() {
			t.Errorf("the repeated run says it %d times, want %d", got, want)
		}
	}
}

// The service manager and everything it starts come first.
func TestTheRepeatedRunLetsTheComputerStart(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"off"}`)
	c, _, _ := testCLI(t, dataDir)
	cutOff(t, &c, dataDir, "1.3.0", nil)
	was, since := sinceBoot, afterBoot-time.Second
	sinceBoot = func() time.Duration { return since }
	t.Cleanup(func() { sinceBoot = was })
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil || !c.unfinished() {
		t.Errorf("too soon: Run = %v, unfinished: %t", err, c.unfinished())
	}
	since = afterBoot
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil || c.unfinished() {
		t.Errorf("then: Run = %v, unfinished: %t", err, c.unfinished())
	}
}
