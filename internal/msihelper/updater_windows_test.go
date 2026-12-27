// SPDX-License-Identifier: BUSL-1.1

package msihelper_test

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/internal/msihelper"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func TestTheUpdaterWaitsForAnInstallerOfAnotherProgram(t *testing.T) {
	var out, logged bytes.Buffer
	dir := filepath.Join(t.TempDir(), "data")
	c := update.CLI{
		Product: update.Product{Name: "Roots test"}, Running: "1.2.0", DataDir: dir, LockDir: dir,
		SetupComplete: func() (bool, error) { return true, nil },
		Log:           slog.New(slog.NewTextHandler(&logged, nil)), Out: &out,
	}
	if err := update.SaveSettings(dir, update.Settings{Mode: update.ModeCheck}); err != nil {
		t.Fatal(err)
	}
	ended := msihelper.InstallSlowly(t)
	settleErr := c.Run(t.Context(), update.Args{Settle: true})
	select {
	case err := <-ended:
		t.Fatalf("the installer had ended already, so this test shows nothing: %v", err)
	default:
	}
	if errors.Is(settleErr, update.ErrNotPrivileged) {
		t.Skip("needs an administrator")
	}
	if settleErr != nil || out.Len()+logged.Len() != 0 {
		t.Errorf("--settle = %v, output %q, log %q; want nothing", settleErr, out.String(), logged.String())
	}
	if err := <-ended; err != nil {
		t.Fatalf("the slow installer: %v", err)
	}
}
