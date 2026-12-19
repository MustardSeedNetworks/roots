// SPDX-License-Identifier: BUSL-1.1

// Package callout is the gate every outbound call a product makes on its own
// initiative must pass: an update check today, anything else later. A product
// calls out only once first-run setup is complete and the operator has turned
// that call on; before then no connection is attempted, so a fresh or
// air-gapped install never reaches the network.
//
// The gate is enforced where the request is sent and the connection is made:
// [Gate.Transport] wraps both, so a caller that skips [Gate.Open] still cannot
// connect. Every outbound client a product builds for such a call uses it.
package callout

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

var (
	// ErrSetupPending means first-run setup is not complete.
	ErrSetupPending = errors.New("callout: first-run setup is not complete")
	// ErrOff means the operator has not turned this call on.
	ErrOff = errors.New("callout: turned off")
	// ErrUnknown accompanies ErrSetupPending or ErrOff when the gate could
	// not read the state it needs, so it failed closed.
	ErrUnknown = errors.New("callout: state unknown")
	// ErrNoPredicate means a gate was asked for without one of its
	// predicates. A zero Gate reports it too, joined with ErrUnknown.
	ErrNoPredicate = errors.New("callout: a gate needs both its setup and opt-in predicates")
)

// Gate decides whether the product may call out. Build it with [New]; a zero
// Gate stays closed. Each predicate is asked on every request and connection,
// so a change takes effect without a restart.
type Gate struct {
	setupComplete func() (bool, error)
	enabled       func() (bool, error)
}

// New returns the gate for one kind of call. setupComplete reports whether
// first-run setup has claimed the install; enabled reports whether the
// operator has turned this call on. Both are required.
func New(setupComplete, enabled func() (bool, error)) (Gate, error) {
	if setupComplete == nil || enabled == nil {
		return Gate{}, ErrNoPredicate
	}
	return Gate{setupComplete: setupComplete, enabled: enabled}, nil
}

// Open returns nil when the product may call out, and otherwise why not:
// [ErrSetupPending] or [ErrOff], joined with [ErrUnknown] and the cause when
// the state could not be read. It fails closed.
func (g Gate) Open() error {
	if err := ask(g.setupComplete, ErrSetupPending); err != nil {
		return err
	}
	return ask(g.enabled, ErrOff)
}

func ask(pred func() (bool, error), closed error) error {
	if pred == nil {
		return fmt.Errorf("%w: %w: %w", closed, ErrUnknown, ErrNoPredicate)
	}
	ok, err := pred()
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w: %w", closed, ErrUnknown, err)
	case !ok:
		return closed
	}
	return nil
}

// Transport returns a round tripper over a copy of base that asks [Gate.Open]
// before every request and again before every connection, proxied or direct,
// so neither a new request nor a reused connection outlives a closed gate,
// and a refused dial never reaches the network. A nil base means a transport
// that honours the proxy environment. TLS is layered over the gated dialer,
// so base must not set the deprecated DialTLS hook; DialTLSContext is
// cleared.
func (g Gate) Transport(base *http.Transport) *GatedTransport {
	if base == nil {
		base = &http.Transport{
			Proxy:             http.ProxyFromEnvironment,
			ForceAttemptHTTP2: true,
			IdleConnTimeout:   90 * time.Second,
		}
	}
	t := base.Clone()
	dial := t.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if err := g.Open(); err != nil {
			return nil, err
		}
		return dial(ctx, network, addr)
	}
	t.DialTLSContext = nil
	return &GatedTransport{gate: g, base: t}
}

// GatedTransport is the [http.RoundTripper] [Gate.Transport] returns.
type GatedTransport struct {
	gate Gate
	base *http.Transport
}

// RoundTrip refuses the request while the gate is closed, dropping any idle
// connection a reuse could otherwise send it over.
func (t *GatedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.gate.Open(); err != nil {
		t.base.CloseIdleConnections()
		return nil, err
	}
	return t.base.RoundTrip(req)
}

// CloseIdleConnections closes the transport's idle connections.
func (t *GatedTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }
