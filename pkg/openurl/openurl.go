// SPDX-License-Identifier: BUSL-1.1

// Package openurl opens a web page in the browser of the person at the
// machine's console. An installer runs as root or LocalSystem, the only
// accounts that can read a product's one-time setup code, but the setup page
// must open in the operator's own browser session, never one running as root
// or SYSTEM. Open bridges the two: on macOS it starts the page in the console
// user's login session, on Windows in the active console session under that
// user's token.
//
// A desktop user's own process, such as a product's open command started from
// the app menu, opens the page directly on every OS (open, ShellExecute,
// xdg-open). Linux has no installer-time desktop to reach (a package is
// installed from a terminal, often over SSH), so there root gets
// [ErrUnsupported] and the package prints the link instead.
package openurl

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

var (
	// ErrUnsupported means this platform has no console browser to open.
	ErrUnsupported = errors.New("openurl: opening a browser is not supported on this platform")

	// ErrNoConsoleUser means nobody is signed in at the console (the login
	// window, a headless host, a remote session only), so there is no browser
	// to open the page in.
	ErrNoConsoleUser = errors.New("openurl: no user is signed in at the console")

	// ErrURL means the address is not an absolute https URL.
	ErrURL = errors.New("openurl: not an https URL")
)

// Open opens rawURL in the console user's default browser and returns once
// the browser has been started. Only absolute https URLs are opened: the
// handlers Open goes through would also run a file: or custom-scheme address,
// which an installer has no reason to pass.
func Open(ctx context.Context, rawURL string) error {
	if err := Validate(rawURL); err != nil {
		return err
	}
	return open(ctx, rawURL)
}

// Validate reports whether Open would accept rawURL.
func Validate(rawURL string) error {
	if strings.ContainsFunc(rawURL, func(r rune) bool { return r <= ' ' || r == 0x7f || r == '"' }) {
		return fmt.Errorf("%w: %q holds a space, quote or control character", ErrURL, rawURL)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrURL, err)
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil {
		return fmt.Errorf("%w: %q", ErrURL, rawURL)
	}
	return nil
}
