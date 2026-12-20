// SPDX-License-Identifier: BUSL-1.1

// Package launch opens a product's page in the desktop user's default browser:
// xdg-open on Linux and the BSDs, open on macOS, and ShellExecute on Windows,
// which starts the browser without flashing a console window.
package launch

import (
	"context"
	"fmt"
	"net/url"
)

// Open opens rawURL in the default browser. Only an absolute http or https URL
// is accepted: handing the OS opener anything else (a file path, a custom
// scheme) would run whatever application is registered for it.
func Open(ctx context.Context, rawURL string) error {
	return open(ctx, rawURL, systemOpen)
}

func open(ctx context.Context, rawURL string, opener func(context.Context, string) error) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("launch: parse %q: %w", rawURL, err)
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("launch: %q is not an absolute http(s) URL", rawURL)
	}
	if err := opener(ctx, u.String()); err != nil {
		return fmt.Errorf("launch: open %s: %w", u.Redacted(), err)
	}
	return nil
}
