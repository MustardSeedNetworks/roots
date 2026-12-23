// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"syscall"

	"golang.org/x/sys/windows"
)

// outOfSockets are the errors for no socket or no memory for one that Go does
// not call temporary.
var outOfSockets = []syscall.Errno{windows.WSAEMFILE, windows.WSAENOBUFS}
