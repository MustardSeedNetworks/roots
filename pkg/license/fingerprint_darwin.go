// SPDX-License-Identifier: BUSL-1.1

//go:build darwin

package license

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sysGethostuuid is gethostuuid's number in xnu's syscalls.master. x/sys/unix
// marks its constant deprecated in favour of the libSystem wrapper, which
// cannot be reached without cgo; the number is the stable kernel ABI
// (pkg/securedir does the same).
const sysGethostuuid = 142

// hostUUIDWait bounds how long gethostuuid waits for the platform UUID to be
// published early in boot; a running daemon gets it immediately.
const hostUUIDWait = 5

// machineID returns the hardware UUID, the value ioreg reports as
// IOPlatformUUID. It is read with the gethostuuid system call rather than by
// running ioreg: on macOS an exec from a daemon can wedge the child in
// nw_settings_child_has_forked (seed#2530). The raw syscall keeps roots
// free of cgo, which stem's darwin build does not enable.
func machineID() (string, error) {
	var id [16]byte
	wait := unix.Timespec{Sec: hostUUIDWait}
	_, _, errno := unix.Syscall(sysGethostuuid, uintptr(unsafe.Pointer(&id[0])), uintptr(unsafe.Pointer(&wait)), 0)
	if errno != 0 {
		return "", noIdentity(ReasonNoPlatformUUID,
			"macOS did not give this Mac's hardware UUID, so a license cannot be bound to it.", errno)
	}
	// Uppercase 8-4-4-4-12, the form IOPlatformUUID takes.
	return fmt.Sprintf("%X-%X-%X-%X-%X", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16]), nil
}
