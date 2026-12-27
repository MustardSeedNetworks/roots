// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/windowstest"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// packageOnly installs a real package, and stands in for the service.
type packageOnly struct {
	*fakeMethod
	exe, file string
}

func (m packageOnly) Apply(ctx context.Context, _ string) error {
	return update.ApplyPackage(ctx, m.exe, m.file)
}

// The other installation begins while the service is stopped, and the last look sees it, so
// that no package command runs. Or it begins after that, and Windows Installer itself turns
// the updater's away.
func TestAnUpdateThatMeetsAnotherInstallationHasNotBegun(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an administrator")
	}
	for name, tc := range map[string]struct {
		begins     func(f *fixture) bool
		turnedAway bool
	}{
		"seen by the last look": {begins: func(f *fixture) bool { return slices.Contains(f.method.calls, "stop") }},
		"after it":              {begins: func(f *fixture) bool { return f.unfinished() && !f.untouched() }, turnedAway: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := beforeUpdate(t)
			exe := filepath.Join(t.TempDir(), "widget.exe")
			writeFile(t, exe, "old")
			file := windowstest.SlowPackage(t)
			t.Cleanup(update.RealInstaller())
			askForInstall(t, f, update.TriggerRequest)
			f.updater.Method = packageOnly{f.method, exe, file}
			var ended <-chan error
			update.SetAfterStep(f.updater, func() {
				if ended == nil && tc.begins(f) {
					ended = windowstest.InstallSlowly(t, file)
				}
			})
			if err := update.RunScheduled(t.Context(), f.updater); err != nil {
				t.Errorf("Run = %v", err)
			}
			if ended == nil {
				t.Fatal("no other installation was started")
			}
			select {
			case err := <-ended:
				t.Fatalf("the other installation had ended already, so this test shows nothing: %v", err)
			default:
			}
			if got := strings.Join(f.method.calls, " "); got != "stop start" {
				t.Errorf("calls %q, want the service stopped and started", got)
			}
			st, _, err := update.LoadStatus(f.dataDir)
			if err != nil || st.Outcome != update.OutcomePackagesBusy || strings.Contains(st.Error, "1618") != tc.turnedAway {
				t.Errorf("status = %+v, %v", st, err)
			}
			if _, found, err := update.PendingRequest(f.dataDir); err != nil || !found {
				t.Errorf("the request is there: %t, %v", found, err)
			}
			if got, err := os.ReadFile(exe); err != nil || string(got) != "old" || f.unfinished() {
				t.Errorf("the program is %q, %v; unfinished: %t", got, err, f.unfinished())
			}
			if err = <-ended; err != nil {
				t.Errorf("the other installation: %v", err)
			}
		})
	}
}

// The same with a real installation, which is over before the next run settles the update.
func TestALaterReleaseWaitsForARealInstallation(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an administrator")
	}
	file := windowstest.SlowPackage(t)
	t.Cleanup(update.RealInstaller())
	f := failingUpdate(t)
	if !cutAt(t, f.updater, f.onceBegun) {
		t.Fatal("the update was not cut short")
	}
	f.updater.Running, f.updater.Source = "0.30.0", fakeSource{latest: "v0.30.0"}
	f.updater.Health = func(context.Context, string) error { return nil }
	calls := len(f.method.calls)
	ended := windowstest.InstallSlowly(t, file)
	_, err := f.updater.Run(t.Context())
	select {
	case err = <-ended:
		t.Fatalf("the other installation had ended already, so this test shows nothing: %v", err)
	default:
	}
	if did := f.method.calls[calls:]; err == nil || !strings.Contains(err.Error(), "It goes on by itself") || len(did) != 0 || !f.unfinished() {
		t.Errorf("Run = %v, unfinished: %t, and it did %v", err, f.unfinished(), did)
	}
	if err = <-ended; err != nil {
		t.Errorf("the other installation: %v", err)
	}
	for until := time.Now().Add(time.Minute); ; time.Sleep(time.Second) { // Windows Installer lingers a moment
		if _, err = f.updater.Run(t.Context()); errors.Is(err, update.ErrSuperseded) || time.Now().After(until) {
			break
		}
	}
	if !errors.Is(err, update.ErrSuperseded) || f.unfinished() {
		t.Errorf("after the installation: Run = %v, unfinished: %t", err, f.unfinished())
	}
}
