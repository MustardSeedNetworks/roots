// SPDX-License-Identifier: BUSL-1.1

// Package iperf3 finds and starts the iperf3 a product runs its speed tests with.
//
// A product's service has a PATH that is not the one an operator sees. So [Find] looks
// where a program for the whole computer lies, never in a user's own folders, and on
// Windows it refuses one that ordinary users can replace. A service starts it with
// [Command], which gives it no rights: an iperf3 needs none.
//
// On macOS and Linux nothing about the program is checked: there Find relies on the PATH
// the service manager sets.
package iperf3

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// ErrNotInstalled means that there is no iperf3 to be found.
var ErrNotInstalled = errors.New("iperf3 is not installed")

// ReplaceableError means that there is an iperf3, but that ordinary users can replace it,
// so a service must not run it. Windows only.
type ReplaceableError struct {
	// Path is the program that was found.
	Path string
	// Err says who can change what.
	Err error
}

func (e *ReplaceableError) Error() string {
	return "ordinary users can replace " + e.Path + ": " + e.Err.Error()
}

func (e *ReplaceableError) Unwrap() error { return e.Err }

// NotStartableError means that there is an iperf3, but that the account [Command] runs it as
// may not read it, as an installer may leave it. Windows only.
type NotStartableError struct {
	// Path is the program that was found.
	Path string
	// Err says what cannot be read.
	Err error
}

func (e *NotStartableError) Error() string {
	return "cannot start " + e.Path + ": " + e.Err.Error()
}

func (e *NotStartableError) Unwrap() error { return e.Err }

// Find returns the full path of the iperf3 to run: the product's own copy in one of the
// folders own, then on Windows the one winget installed for the whole computer, then the
// first in PATH. The winget one has to be looked for, because a service that is running
// keeps the PATH it was started with. Start it with [Command] only.
//
// LocalService, as which a service starts the program, cannot read what winget installed. So
// the service lets it read winget's folder, once it has checked it, and logs that.
// Nobody else gets anything, and no other folder is changed.
//
// Without a program to run it returns [ErrNotInstalled], or a [*ReplaceableError] or a
// [*NotStartableError] for the first one it found, or says what kept it from checking. It
// looks again every time, so an iperf3 installed later is found.
func Find(own ...string) (string, error) {
	winget, account := wingetDirs(), account()
	return find(slices.Concat(own, winget, filepath.SplitList(os.Getenv("PATH"))), func(path string) error {
		changed, err := securedir.VerifyProgramFor(path, account, slices.Contains(winget, filepath.Dir(path)))
		if changed {
			slog.Info("let LocalService read the iperf3 that winget installed", "event", "iperf3.readable", "folder", filepath.Dir(path))
		}
		return err
	})
}

func find(dirs []string, verify func(path string) error) (string, error) {
	var refused error
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		path, err := exec.LookPath(filepath.Join(dir, program))
		if err != nil {
			continue
		}
		err = verify(path)
		switch {
		case err == nil:
			return path, nil
		case errors.Is(err, os.ErrNotExist), refused != nil:
		case errors.Is(err, securedir.ErrUnsafeAccess), errors.Is(err, securedir.ErrUntrustedOwner), errors.Is(err, securedir.ErrReparsePoint):
			refused = &ReplaceableError{Path: path, Err: err}
		case errors.Is(err, securedir.ErrNotReadable):
			refused = &NotStartableError{Path: path, Err: err}
		default:
			refused = fmt.Errorf("could not check who can replace %s: %w", path, err)
		}
	}
	if refused != nil {
		return "", refused
	}
	return "", ErrNotInstalled
}

// Command prepares a run of the iperf3 at path, which [Find] returned. The program needs no
// rights, so on Windows a service that runs as LocalSystem starts it as LocalService without
// privileges. If that is not possible, Command fails.
//
// It runs in its own folder, and on Windows with a PATH of only that and the system's
// folders, so that Windows takes its libraries from nowhere else.
func Command(ctx context.Context, path string, args ...string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = filepath.Dir(path)
	if err := confine(cmd); err != nil {
		return nil, fmt.Errorf("start iperf3 without rights: %w", err)
	}
	return cmd, nil
}
