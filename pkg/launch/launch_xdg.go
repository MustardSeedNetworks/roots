// SPDX-License-Identifier: BUSL-1.1

//go:build !darwin && !windows

package launch

import (
	"context"
	"os/exec"
)

func systemOpen(ctx context.Context, u string) error {
	return exec.CommandContext(ctx, "xdg-open", u).Run()
}
