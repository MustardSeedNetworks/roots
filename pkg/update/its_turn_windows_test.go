// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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

// The other installation begins after the last look, and Windows Installer itself turns the
// updater's away.
func TestAnUpdateThatWindowsInstallerTurnsAwayHasNotBegun(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an administrator")
	}
	f := beforeUpdate(t)
	exe := filepath.Join(t.TempDir(), "widget.exe")
	writeFile(t, exe, "old")
	file := windowstest.SlowPackage(t)
	t.Cleanup(update.RealInstaller())
	askForInstall(t, f, update.TriggerRequest)
	f.updater.Method = packageOnly{f.method, exe, file}
	var ended <-chan error
	update.SetAfterStep(f.updater, func() {
		if ended == nil && slices.Contains(f.method.calls, "stop") {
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
	if err != nil || st.Outcome != update.OutcomePackagesBusy || !strings.Contains(st.Error, "1618") {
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
}
