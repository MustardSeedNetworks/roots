// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"context"
	"time"
)

// SetVerifyDir swaps the directory-trust check and returns a restore func.
func SetVerifyDir(f func(string) error) func() {
	old := verifyDir
	verifyDir = f
	return func() { verifyDir = old }
}

// ListenPolling is [Listen] with the certificate poll interval set by the
// test.
func ListenPolling(ctx context.Context, cfg Config, interval time.Duration) (*Listener, error) {
	return listen(ctx, cfg, interval)
}
