// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// stoppedFixture has a stopped service and an update that somebody asked for.
func stoppedFixture(t *testing.T) *fixture {
	t.Helper()
	f := beforeUpdate(t)
	f.method.down = true
	askForInstall(t, f, update.TriggerRequest)
	return f
}

func askForInstall(t *testing.T, f *fixture, trigger update.Trigger) {
	t.Helper()
	if err := update.SaveRequest(f.dataDir, update.Request{
		Action: update.ActionInstall, Trigger: trigger, RequestedAt: time.Now(), By: "admin", Version: "0.29.0",
	}); err != nil {
		t.Fatal(err)
	}
}

// Nobody asked for the scheduled run, nor for the one it leaves behind.
func TestAnAutomaticRunLeavesAStoppedServiceAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		kept    bool
		disable error
	}{"scheduled": {}, "kept": {kept: true}, "disabled": {disable: update.ErrServiceDisabled}} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			f.method.down, f.method.downErr = tc.disable == nil, tc.disable
			if tc.kept {
				askForInstall(t, f, update.TriggerAutomatic)
			}
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrServiceStopped) {
				t.Errorf("Run = %v", err)
			}
			f.assertUntouched(t)
		})
	}
}

// The update may be what repairs a service that has failed.
func TestAnAutomaticRunUpdatesAFailedService(t *testing.T) {
	f := beforeUpdate(t) // Down says false for one that has failed
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("Run = %q, %v", got, err)
	}
}

func TestAnUpdateOnRequestStartsAStoppedService(t *testing.T) {
	f := stoppedFixture(t)
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("Run = %q, %v", got, err)
	}
	if want := []string{"stop", "apply v0.29.0", "start"}; !slices.Equal(f.method.calls, want) {
		t.Errorf("calls = %v; want %v", f.method.calls, want)
	}
}

func TestAnUndoneUpdateLeavesAStoppedServiceStopped(t *testing.T) {
	f := stoppedFixture(t)
	f.healthy = func(version string) bool { return version != "0.29.0" }
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v", err)
	}
	want := []string{"stop", "apply v0.29.0", "start", "stop", "reapply v0.28.0", "start", "stop"}
	if !slices.Equal(f.method.calls, want) {
		t.Errorf("calls = %v; want %v", f.method.calls, want)
	}
}

// Wherever the power fails, the service ends up as the update would have left it.
func TestACutUpdateLeavesTheServiceAsItWas(t *testing.T) {
	for name, down := range map[string]bool{"ran": false, "stopped": true} {
		t.Run(name, func(t *testing.T) { cutEverywhere(t, down) })
	}
}

func cutEverywhere(t *testing.T, down bool) {
	t.Helper()
	before := "start"
	if down {
		before = "stop"
	}
	undone, kept := 0, 0
	for steps := 1; ; steps++ {
		f := stoppedFixture(t)
		f.method.down = down
		f.healthy = func(version string) bool { return version != "0.29.0" || steps%2 == 0 }
		count := 0
		step := func() {
			if count++; count == steps {
				panic(powerCut{})
			}
		}
		f.updater.Method = steppedMethod{f.method, step}
		if !cutAt(t, f.updater, step) && steps%2 == 1 {
			break
		}
		f.updater.Method = f.method
		f.updater.Running = afterCut(f, "0.28.0")
		f.updater.Source = fakeSource{latest: "v" + f.updater.Running}
		last := func() string {
			if len(f.method.calls) == 0 {
				return before
			}
			return f.method.calls[len(f.method.calls)-1]
		}
		f.method.down = last() == "stop"
		_, err := f.updater.Run(t.Context())
		switch f.read(t, "installed") {
		case "v0.29.0":
			kept++
			if last() != "start" {
				t.Errorf("step %d: 0.29.0 does not run: %v", steps, f.method.calls)
			}
		default:
			undone++
			if last() != before {
				t.Errorf("step %d: the service was not left as it was: %v (%v)", steps, f.method.calls, err)
			}
		}
	}
	if undone == 0 || kept == 0 {
		t.Errorf("%d undone and %d kept: the test is not cutting where it thinks", undone, kept)
	}
	t.Logf("%d cuts undone, %d cuts with the update kept", undone, kept)
}

func TestAFailedRollbackLeavesAStoppedServiceStopped(t *testing.T) {
	f := updated(t)
	f.method.down = true
	f.healthy = func(version string) bool { return version != "0.28.0" }
	requestRollback(t, f.dataDir)
	if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "0.29.0 was restored") {
		t.Fatalf("Run = %v", err)
	}
	want := []string{"stop", "reapply v0.28.0", "start", "stop", "apply v0.29.0", "start", "stop"}
	if !slices.Equal(f.method.calls, want) {
		t.Errorf("calls = %v; want %v", f.method.calls, want)
	}
}

func TestAnUpdateThatCannotBeginLeavesAStoppedServiceStopped(t *testing.T) {
	f := stoppedFixture(t)
	f.method.failStop = 1
	if _, err := f.updater.Run(t.Context()); err == nil {
		t.Fatal("Run said nothing")
	}
	f.assertUntouched(t)
}

func TestADisabledServiceRefusesAnUpdateAndARollback(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.method.downErr = update.ErrServiceDisabled
	askForInstall(t, f, update.TriggerRequest)
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrServiceDisabled) || errors.Is(err, update.ErrServiceStopped) {
		t.Errorf("the update: %v", err)
	}
	f.assertUntouched(t)

	f = updated(t)
	f.method.downErr = update.ErrServiceDisabled
	requestRollback(t, f.dataDir)
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrServiceDisabled) || len(f.method.calls) != 0 {
		t.Errorf("the rollback: %v after %v", err, f.method.calls)
	}
	if !pointExists(f) {
		t.Error("the rollback point is gone")
	}
}

func TestDownReadsTheServiceManager(t *testing.T) {
	const linux, mac = "/usr/bin/widget", "/usr/local/widget/widget"
	for name, tc := range map[string]struct {
		goos, exe string
		answers   map[string]string
		want      bool
		enable    string
		fails     string
	}{
		"systemd, runs":    {goos: "linux", exe: linux, answers: map[string]string{"show": "LoadState=loaded\nActiveState=active\n"}},
		"systemd, stopped": {goos: "linux", exe: linux, answers: map[string]string{"show": "LoadState=loaded\nActiveState=inactive\n"}, want: true},
		"systemd, failed":  {goos: "linux", exe: linux, answers: map[string]string{"show": "LoadState=loaded\nActiveState=failed\n"}},
		"systemd, masked": {goos: "linux", exe: linux, answers: map[string]string{"show": "LoadState=masked\nActiveState=inactive\n"},
			enable: "`sudo systemctl unmask widget`"},
		"systemd, not found": {goos: "linux", exe: linux, answers: map[string]string{"show": "LoadState=not-found\nActiveState=inactive\n"},
			fails: `"not-found"`},
		"launchd, loaded": {goos: "darwin", exe: mac, answers: map[string]string{"print": "runs = 1\n",
			"print-disabled": "\tdisabled services = {\n\t\t\"com.widget\" => enabled\n\t\t\"com.other\" => disabled\n"}},
		"launchd, not loaded": {goos: "darwin", exe: mac, answers: map[string]string{"print-disabled": "disabled services = {\n"}, want: true},
		"launchd, disabled": {goos: "darwin", exe: mac, answers: map[string]string{"print-disabled": "\t\t\"com.widget\" => disabled\n"},
			enable: "`sudo launchctl enable system/com.widget`"},
		"launchd, disabled on an older system": {goos: "darwin", exe: mac, answers: map[string]string{"print-disabled": "\t\t\"com.widget\" => true\n"},
			enable: "`sudo launchctl enable system/com.widget`"},
	} {
		t.Run(name, func(t *testing.T) {
			run := func(_ context.Context, name string, args ...string) ([]byte, error) {
				if name == "dpkg" {
					return nil, nil
				}
				if out, ok := tc.answers[args[0]]; ok {
					return []byte(out), nil
				}
				return []byte("Could not find service"), errors.New("exit status 113")
			}
			m, err := update.Detect(t.Context(), run, widget, tc.goos, tc.exe, "1.0.0")
			if err != nil {
				t.Fatal(err)
			}
			down, err := m.Down(t.Context())
			if tc.enable != "" {
				if !errors.Is(err, update.ErrServiceDisabled) || !strings.Contains(err.Error(), tc.enable) {
					t.Errorf("Down = %v; want how to enable it", err)
				}
				return
			}
			if tc.fails != "" {
				if err == nil || !strings.Contains(err.Error(), tc.fails) {
					t.Errorf("Down = %v; want an error that names %s", err, tc.fails)
				}
				return
			}
			if down != tc.want || err != nil {
				t.Errorf("Down = %v, %v; want %v", down, err, tc.want)
			}
		})
	}
}
