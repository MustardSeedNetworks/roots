// SPDX-License-Identifier: BUSL-1.1

package openurl

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// consoleOwner is the uid that owns /dev/console: the user signed in at the
// login window's place, or root while the login window itself is showing.
var consoleOwner = func() (uint32, error) {
	fi, err := os.Stat("/dev/console")
	if err != nil {
		return 0, fmt.Errorf("openurl: find the console user: %w", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("openurl: find the console user: no owner for /dev/console")
	}
	return st.Uid, nil
}

var (
	euid = os.Geteuid
	run  = func(cmd *exec.Cmd) error { return cmd.Run() }
)

func open(ctx context.Context, rawURL string) error {
	cmd, err := command(ctx, rawURL)
	if err != nil {
		return err
	}
	if err = run(cmd); err != nil {
		return fmt.Errorf("openurl: %s: %w", cmd.Path, err)
	}
	return nil
}

// command is the open(1) run that shows rawURL to the console user. A user
// process opens it directly. Root (a package postinstall) opens it in the
// console user's login session and as that user: launchctl asuser alone keeps
// root's identity, so the browser would run as root.
func command(ctx context.Context, rawURL string) (*exec.Cmd, error) {
	if euid() != 0 {
		return exec.CommandContext(ctx, "/usr/bin/open", rawURL), nil
	}
	uid, err := consoleOwner()
	if err != nil {
		return nil, err
	}
	if uid == 0 {
		return nil, ErrNoConsoleUser
	}
	id := strconv.FormatUint(uint64(uid), 10)
	// sudo takes "#<uid>" for a user by number, so no name lookup is needed.
	return exec.CommandContext(ctx, "/bin/launchctl", "asuser", id,
		"/usr/bin/sudo", "-u", "#"+id, "--", "/usr/bin/open", rawURL), nil
}
