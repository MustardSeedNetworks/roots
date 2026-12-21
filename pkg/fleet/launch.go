// SPDX-License-Identifier: BUSL-1.1

package fleet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"

	"github.com/MustardSeedNetworks/roots/pkg/openurl"
)

// Hints are a product's own instructions, in full sentences, for the two
// outcomes an operator can fix.
type Hints struct {
	// Start says how to start the product's service: "Start the seed service
	// (sudo systemctl start seed), then run `seed open` again."
	Start string
	// InstallCA says how to trust the product's certificate: "Trust Seed's
	// certificate with `sudo seed install-ca`, then run `seed open` again."
	InstallCA string
}

// Launch opens the running product's page in the default browser: what each
// product's `open` verb and its app-menu shortcut run.
//
// From a terminal (interactive), it reports what it found: "Opened X at URL",
// or an error wrapping [ErrNotRunning] or [ErrUnverified] that carries the
// matching hint. From a menu or Finder, where printed output goes unseen,
// every outcome opens the browser: at the found instance, or at the product's
// canonical port, where the browser itself shows that the page cannot be
// reached or its certificate is not trusted.
//
// With no browser to open it in ([openurl.ErrUnsupported],
// [openurl.ErrNoConsoleUser]), it prints "X is running at URL" and succeeds.
// Each product maps the errors to its own exit codes.
func Launch(ctx context.Context, product, host string, out io.Writer, interactive bool, hints Hints) error {
	return launch(ctx, Find, openurl.Open, product, host, out, interactive, hints)
}

func launch(
	ctx context.Context,
	find func(ctx context.Context, product, host string) (Instance, error),
	open func(ctx context.Context, rawURL string) error,
	product, host string,
	out io.Writer,
	interactive bool,
	hints Hints,
) error {
	p, ok := Lookup(product)
	if !ok {
		return fmt.Errorf("fleet: unknown product %q", product)
	}
	inst, err := find(ctx, product, host)
	if err != nil && !interactive {
		inst, err = Instance{Port: p.Port}, nil
	}
	switch {
	case errors.Is(err, ErrNotRunning):
		return hintedError{fmt.Sprintf("%s is not running. %s", p.DisplayName, hints.Start), err}
	case errors.Is(err, ErrUnverified):
		return hintedError{fmt.Sprintf("a service on %s's ports presented a certificate this computer does not trust. %s",
			p.DisplayName, hints.InstallCA), err}
	case err != nil:
		return err
	}

	page := (&url.URL{Scheme: "https", Host: net.JoinHostPort(host, strconv.Itoa(int(inst.Port))), Path: "/"}).String()
	err = open(ctx, page)
	switch {
	case err == nil:
		_, err = fmt.Fprintf(out, "Opened %s at %s\n", p.DisplayName, page)
		return err
	case errors.Is(err, openurl.ErrUnsupported), errors.Is(err, openurl.ErrNoConsoleUser):
		_, err = fmt.Fprintf(out, "%s is running at %s\n", p.DisplayName, page)
		return err
	default:
		return err
	}
}

// hintedError reads as the operator's message and still matches its sentinel.
type hintedError struct {
	message string
	err     error
}

func (e hintedError) Error() string { return e.message }
func (e hintedError) Unwrap() error { return e.err }
