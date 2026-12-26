// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/release"
)

// plainInstall is an install method and a fetcher with nothing behind them.
type plainInstall struct{ fail error }

func (plainInstall) Name() string                            { return "plain" }
func (plainInstall) Asset(version, _ string) (string, error) { return "widget-" + version, nil }
func (i plainInstall) Apply(context.Context, string) error   { return i.fail }
func (plainInstall) Reapply(context.Context, string) error   { return nil }
func (plainInstall) Stop(context.Context) error              { return nil }
func (plainInstall) Start(context.Context) error             { return nil }
func (plainInstall) Down(context.Context) (bool, error)      { return false, nil }
func (plainInstall) Restarts(context.Context) (int, error)   { return 0, nil }
func (plainInstall) Verify(string, string, string) error     { return nil }
func (plainInstall) Fetch(_ context.Context, _ release.Source, _, asset, dir string) (string, error) {
	path := filepath.Join(dir, asset)
	return path, os.WriteFile(path, nil, 0o600)
}

// second is a product's own package, installed after the product's.
type second struct {
	Method
	installed *[]string
}

func (s second) Apply(ctx context.Context, path string) error {
	if err := s.Method.Apply(ctx, path); err != nil {
		return err
	}
	*s.installed = append(*s.installed, filepath.Base(path))
	return nil
}

func TestCLIExtendFollowsTheUpdate(t *testing.T) {
	errSecond := errors.New("the second package was refused")
	for name, tc := range map[string]struct {
		install   error
		extension error
		outcome   Outcome
		detail    string
		followed  bool
	}{
		"the addition works":          {outcome: OutcomeInstalled, followed: true},
		"the addition fails":          {extension: errSecond, outcome: OutcomeInstalled, detail: errSecond.Error(), followed: true},
		"the update fails with it":    {install: fs.ErrPermission, extension: errSecond, outcome: OutcomeRolledBack, detail: "permission denied\n" + errSecond.Error()},
		"the update fails on its own": {install: fs.ErrPermission, outcome: OutcomeRolledBack, detail: "permission"},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"check"}`)
			c, _, logged := testCLI(t, dataDir)
			c.updater = func(context.Context, string) (*Updater, error) {
				method := plainInstall{fail: tc.install}
				return &Updater{
					Product: c.Product, Verifier: method, Source: latestSource{tag: "v1.3.0"}, Method: method,
					DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running, Health: c.DaemonHealth,
				}, nil
			}
			var installed []string
			c.Extend = func(_ context.Context, u *Updater) func() error {
				u.Method = second{Method: u.Method, installed: &installed}
				return func() error { return tc.extension }
			}

			err := c.Run(t.Context(), Args{})
			if (err != nil) != (tc.install != nil) {
				t.Fatalf("Run = %v; only the update's own failure is the verb's", err)
			}
			if followed := len(installed) == 1 && installed[0] == "widget-1.3.0"; followed != tc.followed {
				t.Errorf("the addition installed %v, want it to follow: %v", installed, tc.followed)
			}
			status, _, err := LoadStatus(dataDir)
			if err != nil {
				t.Fatal(err)
			}
			if status.Outcome != tc.outcome || !strings.Contains(status.Error, tc.detail) ||
				(tc.detail == "" && status.Error != "") {
				t.Errorf("status = %+v, want %s with detail %q", status, tc.outcome, tc.detail)
			}
			if reported := strings.Contains(logged.String(), "update.extension_failed"); reported != (tc.extension != nil) {
				t.Errorf("logged = %v, want the addition's failure logged: %v", reported, tc.extension != nil)
			}
		})
	}
}

// A saved request starts the service's trigger, a second updater that could win
// the run lock from the command that saved it. The command would then blame a
// run that is not there while the trigger installed.
func TestCLIManualNeverSavesItsRequest(t *testing.T) {
	for name, running := range map[string]bool{"installs": false, "is refused during a run": true} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"check"}`)
			c, _, _ := testCLI(t, dataDir)
			c.updater = func(context.Context, string) (*Updater, error) {
				return &Updater{
					Product: c.Product, Verifier: plainInstall{}, Source: latestSource{tag: "v1.3.0"},
					Method: plainInstall{}, DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running,
					Health: c.DaemonHealth,
				}, nil
			}
			c.Extend = func(context.Context, *Updater) func() error {
				wantNoRequest(t, dataDir)
				return func() error { return nil }
			}
			if running {
				release, err := NewRunGuard(dataDir).Acquire()
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}
			if err := c.Run(t.Context(), Args{}); errors.Is(err, ErrRunActive) != running {
				t.Fatalf("Run = %v, want ErrRunActive: %v", err, running)
			}
			// Refused means refused: nothing is left to install when the run ends.
			wantNoRequest(t, dataDir)
		})
	}
}

// The command still overrides a rollback hold, and answers a kept request.
func TestCLIManualInstallsAHeldRelease(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"automatic"}`)
	c, out, _ := testCLI(t, dataDir)
	holdRelease(t, c, "1.3.0")
	if err := SaveRequest(dataDir, Request{Action: ActionInstall, Trigger: TriggerAutomatic, By: "widget (scheduled)"}); err != nil {
		t.Fatal(err)
	}
	c.updater = func(context.Context, string) (*Updater, error) {
		return &Updater{
			Product: c.Product, Verifier: plainInstall{}, Source: latestSource{tag: "v1.3.0"}, Method: plainInstall{},
			DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running, Health: c.DaemonHealth,
		}, nil
	}
	if err := c.Run(t.Context(), Args{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "overriding the rollback hold") {
		t.Errorf("output = %q", out)
	}
	wantNoRequest(t, dataDir)
}

// A command that finds no release to install has still answered a kept install.
// A rollback an administrator asked for meanwhile is not its to answer.
func TestCLIManualAnswersOnlyAKeptInstall(t *testing.T) {
	for name, tc := range map[string]struct {
		saved Request
		kept  bool
	}{
		"install":  {saved: Request{Action: ActionInstall, Trigger: TriggerAutomatic, By: "widget (scheduled)"}},
		"rollback": {saved: Request{Action: ActionRollback, Trigger: TriggerRequest, By: "admin", Version: "1.1.0"}, kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"automatic"}`)
			if err := SaveRequest(dataDir, tc.saved); err != nil {
				t.Fatal(err)
			}
			c, _, _ := testCLI(t, dataDir)
			c.updater = func(context.Context, string) (*Updater, error) {
				return &Updater{
					Product: c.Product, Source: latestSource{err: errors.New("no route to host")}, Method: plainInstall{},
					DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running,
				}, nil
			}
			if err := c.Run(t.Context(), Args{}); err == nil {
				t.Fatal("Run succeeded without a release")
			}
			if _, found, err := PendingRequest(dataDir); err != nil || found != tc.kept {
				t.Errorf("request kept = %v (%v), want %v", found, err, tc.kept)
			}
		})
	}
}
