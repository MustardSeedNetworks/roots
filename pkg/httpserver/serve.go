// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/MustardSeedNetworks/roots/internal/startsign"
)

// Serving is one [http.Server] serving one listener, from [Start] until
// [Serving.Drain]. What happens around the drain stays with the product:
// which signal or restart request ends the run, what is stopped before and
// after it, and how long it may take.
type Serving struct {
	srv  *http.Server
	done chan error
}

// Start calls [Config.BeforeServing], serves srv on ln in its own goroutine and returns.
// If that fails nothing has been served, ln is closed, and the service has to end. What
// saves something in the service starts after Start has returned. ln already speaks TLS,
// so this is Serve, not ServeTLS. For an installer that waits for a Windows service, this
// is the end of its start, so a product serves here what it is there for and nothing before.
func Start(srv *http.Server, ln *Listener) (*Serving, error) {
	if err := ln.before(); err != nil {
		return nil, errors.Join(err, ln.Close())
	}
	serving := serve(srv, ln)
	startsign.Serves()
	return serving, nil
}

func serve(srv *http.Server, ln net.Listener) *Serving {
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
