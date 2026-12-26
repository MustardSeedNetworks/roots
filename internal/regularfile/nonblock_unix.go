// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package regularfile

import "syscall"

const openNonblock = syscall.O_NONBLOCK
