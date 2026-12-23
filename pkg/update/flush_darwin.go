// SPDX-License-Identifier: BUSL-1.1

package update

import "golang.org/x/sys/unix"

// flushInstalled writes out what the installer put in place and what was renamed
// beside it. A copy has flushed each of its files already.
func flushInstalled(_, _ string) error { return unix.Sync() }
