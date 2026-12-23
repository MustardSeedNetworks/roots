// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package httpserver

import "syscall"

// outOfSockets are the errors for no memory for a socket, which Go does not call
// temporary.
var outOfSockets = []syscall.Errno{syscall.ENOBUFS, syscall.ENOMEM}
