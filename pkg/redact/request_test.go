// SPDX-License-Identifier: BUSL-1.1

package redact_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

const quoted = "https://SENTINEL@mirror.example/SENTINEL"

// An error around a known one can quote an address, so only the known one's own
// text is passed on.
func TestRequestErrorPassesOnOnlyTheKnownText(t *testing.T) {
	t.Parallel()
	known := errors.New("stopped after 10 redirects")
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	for want, inner := range map[string]error{
		"EOF":                                   io.EOF,
		"unexpected EOF":                        io.ErrUnexpectedEOF,
		"context canceled":                      context.Canceled,
		"context deadline exceeded":             context.DeadlineExceeded,
		http.ErrSchemeMismatch.Error():          http.ErrSchemeMismatch,
		"stopped after 10 redirects":            known,
		"dial tcp: connection refused":          refused,
		"the server's answer could not be read": errors.New("malformed answer"),
	} {
		for name, err := range map[string]error{
			"as it is":     inner,
			"wrapped":      fmt.Errorf("proxy %s: %w", quoted, inner),
			"in one URL":   &url.Error{Op: "Post", URL: quoted, Err: inner},
			"in two URLs":  &url.Error{Op: "Post", URL: "x", Err: &url.Error{Op: "Get", URL: quoted, Err: inner}},
			"URL, wrapped": fmt.Errorf("%s: %w", quoted, &url.Error{Op: "Post", URL: quoted, Err: inner}),
		} {
			if got := redact.RequestError(err, known); got != want {
				t.Errorf("%s, %s: %q", want, name, got)
			}
		}
	}
}
