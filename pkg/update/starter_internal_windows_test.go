// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// The task scheduler answers for a task that is not there, one that is enabled
// and one that is disabled.
func TestStarterAsksTheTaskScheduler(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") == "" {
		t.Skip("registers a scheduled task: only on a throwaway computer")
	}
	system, err := systemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	product := starterProduct
	product.WindowsTask = "Roots Starter Test"
	schtasks := func(args ...string) {
		t.Helper()
		if _, runErr := ExecRunner(t.Context(), filepath.Join(system, "schtasks.exe"), args...); runErr != nil {
			t.Fatal(runErr)
		}
	}
	s := NewStarter(product, slog.New(slog.DiscardHandler))
	want := func(state StarterState) {
		t.Helper()
		down, _ := errors.AsType[*StarterError](s.Check(t.Context()))
		if (down == nil) != (state == "") || down != nil && down.State != state {
			t.Errorf("Check = %v, want %q", down, state)
		}
		if s.silent.Load() {
			t.Error("the task scheduler gave no usable answer")
		}
	}

	want(StarterMissing)
	schtasks("/Create", "/TN", product.WindowsTask, "/TR", "whoami.exe", "/SC", "DAILY", "/ST", "03:00", "/RU", "SYSTEM", "/F")
	removed := false
	remove := func() {
		schtasks("/Delete", "/TN", product.WindowsTask, "/F")
		removed = true
	}
	defer func() {
		if !removed {
			remove()
		}
	}()
	want("")
	if err = s.Start(t.Context()); err != nil {
		t.Errorf("Start = %v", err)
	}
	schtasks("/Change", "/TN", product.WindowsTask, "/DISABLE")
	want(StarterOff)
	if down, ok := errors.AsType[*StarterError](s.Start(t.Context())); !ok || down.State != StarterFailed {
		t.Errorf("Start of a disabled task = %v", down)
	}
	// The command in the hint does what the hint says.
	if off, ok := errors.AsType[*StarterError](s.Check(t.Context())); ok {
		if _, err = ExecRunner(t.Context(), "powershell.exe", "-NoProfile", "-Command", off.Fix); err != nil {
			t.Errorf("%s: %v", off.Fix, err)
		}
	}
	want("")
	if err = s.Start(t.Context()); err != nil {
		t.Errorf("Start after the task was enabled again = %v", err)
	}
	remove()
	want(StarterMissing)
}
