// SPDX-License-Identifier: BUSL-1.1

//go:build !darwin && !windows

package openurl

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

var (
	euid = os.Geteuid
	run  = func(cmd *exec.Cmd) error { return cmd.Run() }
)

// open hands rawURL to xdg-open in a desktop user's own process, such as a
// product's open command from the app menu. Root is a package scriptlet with
// no desktop session to reach, so it gets ErrUnsupported and the package
// prints the link instead.
func open(ctx context.Context, rawURL string) error {
	if euid() == 0 {
		return ErrUnsupported
	}
	cmd := exec.CommandContext(ctx, "xdg-open", rawURL)
	if err := run(cmd); err != nil {
		return fmt.Errorf("openurl: %s: %w", cmd.Path, err)
	}
	return nil
}
