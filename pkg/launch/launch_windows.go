// SPDX-License-Identifier: BUSL-1.1

package launch

import (
	"context"

	"golang.org/x/sys/windows"
)

// systemOpen hands the URL to the shell, which starts the registered browser.
// ShellExecute returns once the shell has dispatched it and has no context to
// honour; ctx is checked first so a cancelled caller launches nothing.
func systemOpen(ctx context.Context, u string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(u)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
