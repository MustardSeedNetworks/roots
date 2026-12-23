// SPDX-License-Identifier: BUSL-1.1

package runas_test

import (
	"fmt"

	"golang.org/x/sys/unix"
)

const untraceable = "dumpable=0"

func traceable() string {
	n, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0)
	if err != nil {
		return err.Error()
	}
	return fmt.Sprintf("dumpable=%d", n)
}
