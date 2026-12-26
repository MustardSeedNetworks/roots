// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"
	"strings"
)

// bootID changes with every start of the computer.
func bootID() (string, error) {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id)), err
}
