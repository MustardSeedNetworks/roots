// SPDX-License-Identifier: BUSL-1.1

//go:build !linux

package hostservice

import (
	"os"
	"runtime"
)

// Running reports whether this process is the service, by the label that launchd
// gives the processes it starts. On Windows it is false: the service's own settings
// are read by its update there.
func (s Service) Running() bool {
	return runtime.GOOS == "darwin" && s.Label != "" && os.Getenv("XPC_SERVICE_NAME") == s.Label
}
