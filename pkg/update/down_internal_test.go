// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type stoppedInstall struct{ plainInstall }

func (stoppedInstall) Down(context.Context) (bool, error) { return true, nil }

func TestCLIScheduledWhileTheServiceIsStopped(t *testing.T) {
	for name, asked := range map[string]bool{"nobody asked": false, "a request waits": true} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"automatic"}`)
			c, out, logged := testCLI(t, dataDir)
			c.updater = func(context.Context, string) (*Updater, error) {
				return &Updater{
					Product: c.Product, Verifier: plainInstall{}, Source: latestSource{tag: "v1.3.0"}, Method: stoppedInstall{},
					DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running, Health: c.DaemonHealth,
				}, nil
			}
			before := Status{At: time.Now().UTC().Truncate(time.Second), Outcome: OutcomeUpToDate, From: "1.2.0"}
			if err := SaveStatus(dataDir, before); err != nil {
				t.Fatal(err)
			}
			if asked {
				if err := SaveRequest(dataDir, Request{
					Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: time.Now(), By: "admin", Version: "1.3.0",
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Fatalf("Run = %v", err)
			}
			status, _, err := LoadStatus(dataDir)
			if err != nil {
				t.Fatal(err)
			}
			said := strings.Count(logged.String(), "level=INFO msg=\"no update was installed: the service is stopped or disabled\"")
			switch {
			case asked && (status.Outcome != OutcomeInstalled || said != 0):
				t.Errorf("status %+v, log %q; want an update", status, logged)
			case !asked && (!reflect.DeepEqual(status, before) || said != 1 || out.Len() != 0):
				t.Errorf("status %+v, output %q, log %q; want one line in the log only", status, out, logged)
			case !asked && (strings.Contains(logged.String(), "level=WARN") || strings.Contains(logged.String(), "level=ERROR")):
				t.Errorf("log %q", logged)
			}
		})
	}
}

// cutService is a service whose updater ends right after stopping it, before the
// update is on record.
type cutService struct {
	plainInstall

	up, cut, broken bool
}

func (s *cutService) Down(context.Context) (bool, error) { return !s.up, nil }

func (s *cutService) Stop(context.Context) error {
	s.up = false
	if s.cut {
		s.cut = false
		panic("cut")
	}
	return nil
}

func (s *cutService) Start(context.Context) error {
	if s.broken {
		return errors.New("it does not start")
	}
	s.up = true
	return nil
}

func TestAServiceThatACutUpdateStoppedStartsAgain(t *testing.T) {
	for _, up := range []bool{true, false} {
		for name, next := range map[string]Args{"settle": {Settle: true}, "scheduled": {Scheduled: true}, "asked": {}} {
			t.Run(fmt.Sprintf("ran before: %v, next run: %s", up, name), func(t *testing.T) {
				dataDir := filepath.Join(t.TempDir(), "data")
				writeSettingsFile(t, dataDir, `{"mode":"check"}`)
				service := &cutService{up: up, cut: true}
				c, _, logged := testCLI(t, dataDir)
				latest := "v1.3.0"
				c.updater = func(context.Context, string) (*Updater, error) {
					if service.broken && name != "asked" {
						return nil, errors.New("nobody owns this installation")
					}
					return &Updater{
						Product: c.Product, Verifier: plainInstall{}, Source: latestSource{tag: latest}, Method: service,
						DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running, Health: c.DaemonHealth, Log: c.Log,
					}, nil
				}
				func() {
					defer func() { _ = recover() }()
					_ = c.Run(t.Context(), Args{})
				}()
				left := func() int {
					found, err := filepath.Glob(filepath.Join(filepath.Dir(dataDir), ".*-update-*"))
					if err != nil {
						t.Fatal(err)
					}
					return len(found)
				}
				if service.cut || service.up || left() != 1 || c.unfinished() {
					t.Fatalf("not cut where it should be: %+v, %d folders", service, left())
				}
				latest = "v1.2.0" // so nothing but the cut can start it

				if service.broken = up; up {
					if err := c.Run(t.Context(), next); err != nil {
						t.Errorf("Run = %v", err)
					}
					if left() != 1 || !strings.Contains(logged.String(), "update.restart_failed") {
						t.Errorf("a service that does not start is forgotten: %s", logged)
					}
					service.broken = false
				}
				if err := c.Run(t.Context(), next); err != nil {
					t.Errorf("Run = %v", err)
				}
				if service.up != up || left() != 0 {
					t.Errorf("the service runs: %v, want %v; %d folders", service.up, up, left())
				}
			})
		}
	}
}

// The updater lives on, and what it was about to stop has to run again.
func TestAnUpdateThatCannotStopTheServiceStartsIt(t *testing.T) {
	f := &stubbornService{cutService{up: true}}
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"check"}`)
	c, _, _ := testCLI(t, dataDir)
	c.updater = func(context.Context, string) (*Updater, error) {
		return &Updater{
			Product: c.Product, Verifier: plainInstall{}, Source: latestSource{tag: "v1.3.0"}, Method: f,
			DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running, Health: c.DaemonHealth,
		}, nil
	}
	if err := c.Run(t.Context(), Args{}); err == nil || !f.up {
		t.Errorf("Run = %v, and the service runs: %v", err, f.up)
	}
}

// stubbornService stops, but too late.
type stubbornService struct{ cutService }

func (s *stubbornService) Stop(context.Context) error {
	s.up = false
	return errors.New("it did not stop in time")
}

// loadedInstall has a service manager that loses the service when it is stopped, and
// does not get that far.
type loadedInstall struct {
	plainInstall

	loads int
}

func (*loadedInstall) Stop(context.Context) error   { return errors.New("it does not stop") }
func (*loadedInstall) Start(context.Context) error  { return errors.New("it does not start") }
func (m *loadedInstall) load(context.Context) error { m.loads++; return nil }

func TestARunThatCannotSettleLoadsOnlyAServiceThatRan(t *testing.T) {
	type marks map[string]any
	update := func(t *testing.T, u *Updater, down bool) (string, marks) {
		t.Helper()
		a := attempt{From: "1.2.0", To: "1.3.0", Down: down}
		work, err := u.stagingDir(a)
		if err != nil {
			t.Fatal(err)
		}
		return work, marks{attemptName: a}
	}
	rollback := func(t *testing.T, u *Updater, down bool) (string, marks) {
		t.Helper()
		if err := makePrivateDir(u.rollbackDir(), u.DataDirTrust); err != nil {
			t.Fatal(err)
		}
		for _, kept := range []string{stateName, previousName, nextName} {
			if err := os.Mkdir(filepath.Join(u.rollbackDir(), kept), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		return u.rollbackDir(), marks{pointName: RollbackPoint{Version: "1.2.0", ReplacedBy: "1.3.0"}, askedName: askedMark{Down: down}}
	}
	for name, begin := range map[string]func(*testing.T, *Updater, bool) (string, marks){"update": update, "rollback": rollback} {
		for _, down := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, stopped before: %v", name, down), func(t *testing.T) {
				dataDir := filepath.Join(t.TempDir(), "data")
				writeSettingsFile(t, dataDir, `{"mode":"off"}`)
				c, _, _ := testCLI(t, dataDir)
				u, err := lookAt(c.Product, dataDir, "1.3.0", c.DataDirTrust)
				if err != nil {
					t.Fatal(err)
				}
				method := &loadedInstall{}
				u.LockDir = dataDir
				u.Method, u.Verifier, u.Source, u.HealthTimeout = method, plainInstall{}, latestSource{}, 20*time.Millisecond
				u.Health = func(context.Context, string) error { return errors.New("not healthy") }
				dir, left := begin(t, u, down)
				for mark, content := range left {
					encoded, encodeErr := json.Marshal(content)
					if encodeErr != nil {
						t.Fatal(encodeErr)
					}
					if err = os.WriteFile(filepath.Join(dir, mark), encoded, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if _, err = u.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "it does not stop") {
					t.Fatalf("Run = %v", err)
				}
				if got := method.loads == 1; got == down {
					t.Errorf("loaded %d times", method.loads)
				}
			})
		}
	}
}
