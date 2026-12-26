// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"context"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// SetReadVerified swaps the check of a discovered certificate and returns a
// restore func.
func SetReadVerified(f func(string, securedir.Options) ([]byte, error)) func() {
	old := readVerified
	readVerified = f
	return func() { readVerified = old }
}

// ListenPolling is [Listen] with the certificate poll interval set by the
// test.
func ListenPolling(ctx context.Context, cfg Config, interval time.Duration) (*Listener, error) {
	return listen(ctx, cfg, interval)
}

// Serve is Start for a listener that is not from Listen.
var Serve = serve
