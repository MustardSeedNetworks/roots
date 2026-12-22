// SPDX-License-Identifier: BUSL-1.1

package update

import "golang.org/x/sys/unix"

// flushInstalled writes out what the package manager installed. dpkg flushes
// its files itself and rpm does not, and an update must not be called finished
// while its program could still turn out empty after a power cut.
func flushInstalled() error {
	unix.Sync()
	return nil
}
