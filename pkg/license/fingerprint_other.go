// SPDX-License-Identifier: BUSL-1.1

//go:build !darwin && !linux && !windows

package license

import (
	"errors"
	"runtime"
)

// machineID has no machine identity to read on this platform.
func machineID() (string, error) {
	return "", errors.New("a license cannot be bound to a host that runs " + runtime.GOOS)
}
