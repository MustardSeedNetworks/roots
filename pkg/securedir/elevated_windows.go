// SPDX-License-Identifier: BUSL-1.1

package securedir

import "golang.org/x/sys/windows"

func elevated() bool { return windows.GetCurrentThreadEffectiveToken().IsElevated() }
