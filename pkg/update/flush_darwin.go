// SPDX-License-Identifier: BUSL-1.1

package update

import "golang.org/x/sys/unix"

// flushInstalled writes out what the installer put in place.
func flushInstalled(_, _ string) error { return unix.Sync() }
