// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
)

// launchd answers for a job of its own, for one it was not given, and for one
// it has never heard of. No rights are needed to ask.
func TestStarterAsksLaunchd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		job   string
		file  bool
		state StarterState
	}{
		{"loaded", "system/com.apple.cfprefsd.xpc.daemon", true, ""},
		{"not loaded", "", true, StarterOff},
		{"not installed", "", false, StarterMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStarter(starterProduct, slog.New(slog.DiscardHandler))
			s.jobs = t.TempDir()
			if tc.file {
				writeEmpty(t, filepath.Join(s.jobs, "com.widget.update.plist"))
			}
			if tc.job != "" {
				s.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
					return ExecRunner(ctx, name, args[0], tc.job)
				}
			}
			down, _ := errors.AsType[*StarterError](s.Check(t.Context()))
			if (down == nil) != (tc.state == "") || down != nil && down.State != tc.state {
				t.Errorf("Check = %v, want %q", down, tc.state)
			}
		})
	}
}
