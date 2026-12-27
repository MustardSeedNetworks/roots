// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/windowstest"
)

func TestACutUpdateWaitsForARealInstaller(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an administrator")
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"off"}`)
	c, _, _ := testCLI(t, dataDir)
	cutOff(t, &c, dataDir, "1.3.0", nil)
	askInstaller = windowsInstaller
	t.Cleanup(func() { askInstaller = nil })

	ended := windowstest.InstallSlowly(t, windowstest.SlowPackage(t))
	err := c.Run(t.Context(), Args{Settle: true})
	select {
	case endErr := <-ended:
		t.Fatalf("the installer had ended already, so this test shows nothing: %v", endErr)
	default:
	}
	if err != nil || !c.unfinished() {
		t.Errorf("during the installation: Run = %v, unfinished: %t; want it to wait", err, c.unfinished())
	}
	if err = <-ended; err != nil {
		t.Fatalf("the slow installer: %v", err)
	}
	if err = c.Run(t.Context(), Args{Settle: true}); err != nil || c.unfinished() {
		t.Errorf("after it: Run = %v, unfinished: %t", err, c.unfinished())
	}
}
