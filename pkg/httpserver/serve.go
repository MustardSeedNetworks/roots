// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
)

// Serving is one [http.Server] serving one listener, from [Start] until
// [Serving.Drain]. What happens around the drain stays with the product:
// which signal or restart request ends the run, what is stopped before and
// after it, and how long it may take.
type Serving struct {
	srv  *http.Server
	done chan error
}

// Start serves srv on ln in its own goroutine and returns at once. ln already
// speaks TLS when it comes from [Listen], so this is Serve, not ServeTLS.
func Start(srv *http.Server, ln net.Listener) *Serving {
	s := &Serving{srv: srv, done: make(chan error, 1)}
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		s.done <- err
		close(s.done)
	}()
	return s
}

// Err delivers once, when Serve returns: the error that stopped it, or nil
// after [Serving.Drain]. A daemon selects on it beside its stop signals so a
// listener that fails after the bind ends the run instead of leaving it
// serving nothing.
func (s *Serving) Err() <-chan error { return s.done }

// Drain stops accepting, waits for in-flight requests until ctx ends, then
// closes whatever is still open, and returns once Serve has returned. The
// result is the drain's error: ctx's error when requests outlived it, or the
// listener's own error if Serve failed first. Connections are closed either
// way, so a caller that treats a slow drain as a warning can go on to stop
// the rest of the process.
func (s *Serving) Drain(ctx context.Context) error {
	err := s.srv.Shutdown(ctx)
	if err != nil {
		_ = s.srv.Close()
	}
	if serveErr := <-s.done; serveErr != nil && err == nil {
		err = serveErr
	}
	return err
}
