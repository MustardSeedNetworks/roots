// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package securedir

import "os"

func elevated() bool { return os.Geteuid() == 0 }
