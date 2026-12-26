// SPDX-License-Identifier: BUSL-1.1

package update

import "golang.org/x/sys/unix"

// bootID changes with every start of the computer.
func bootID() (string, error) { return unix.Sysctl("kern.bootsessionuuid") }
