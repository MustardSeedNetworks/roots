// SPDX-License-Identifier: BUSL-1.1

package servicestop

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
)

// OnPurpose is whether somebody has stopped the service by that name, or has never started
// one that starts by hand. now is its state, and start how it starts, or did before an
// upgrade disabled it. One that has failed is not that, nor is one that Windows is still to
// start with the computer. The service that a failed upgrade puts back looks like the latter,
// so [keptsettings.LeaveStopped] tells if it was stopped before.
func OnPurpose(name string, now svc.Status, start uint32) (bool, error) {
	if now.State != svc.Stopped {
		return false, nil
	}
	switch windows.Errno(now.Win32ExitCode) {
	case windows.ERROR_SUCCESS:
		return true, nil
	case windows.ERROR_SERVICE_NEVER_STARTED:
		if start != mgr.StartAutomatic {
			return true, nil
		}
		return keptsettings.LeftStopped(name)
	default:
		return false, nil
	}
}
