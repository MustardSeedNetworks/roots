// SPDX-License-Identifier: BUSL-1.1

package servicestop

import (
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
)

func TestOnPurpose(t *testing.T) {
	const name = "RootsOnPurpose"
	for title, tc := range map[string]struct {
		now   svc.Status
		start uint32
		left  bool
		want  bool
	}{
		"runs":                              {now: running(1), start: mgr.StartAutomatic},
		"stopped by somebody":               {now: stopped, start: mgr.StartAutomatic, want: true},
		"ended with an error":               {now: refusing, start: mgr.StartAutomatic},
		"ended with an error since":         {now: refusing, start: mgr.StartAutomatic, left: true},
		"disabled, and ended with an error": {now: refusing, start: mgr.StartDisabled},
		"waits for its delayed start":       {now: never, start: mgr.StartAutomatic},
		"put back by a failed upgrade":      {now: never, start: mgr.StartAutomatic, left: true, want: true},
		"started since":                     {now: running(1), start: mgr.StartAutomatic, left: true},
		"manual and never started":          {now: never, start: mgr.StartManual, want: true},
		"disabled and never started":        {now: never, start: mgr.StartDisabled, want: true},
	} {
		t.Run(title, func(t *testing.T) {
			if tc.left {
				if !windows.GetCurrentProcessToken().IsElevated() {
					t.Skip("needs an administrator")
				}
				t.Cleanup(func() {
					if err := keptsettings.DropStopped(name); err != nil {
						t.Error(err)
					}
				})
				if err := keptsettings.LeaveStopped(name); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := OnPurpose(name, tc.now, tc.start); err != nil || got != tc.want {
				t.Errorf("OnPurpose = %t, %v; want %t", got, err, tc.want)
			}
		})
	}
}
