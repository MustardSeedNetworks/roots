// SPDX-License-Identifier: BUSL-1.1

package callout_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/callout"
)

func is(v bool) func() (bool, error) { return func() (bool, error) { return v, nil } }

var errRead = errors.New("state unreadable")

func failing() (bool, error) { return true, errRead }

func TestOpenFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name string
		gate callout.Gate
		want error
	}{
		{name: "zero gate", want: callout.ErrSetupPending},
		{name: "setup pending", gate: callout.Gate{SetupComplete: is(false), Enabled: is(true)}, want: callout.ErrSetupPending},
		{name: "setup state unreadable", gate: callout.Gate{SetupComplete: failing, Enabled: is(true)}, want: callout.ErrUnknown},
		{name: "off", gate: callout.Gate{SetupComplete: is(true), Enabled: is(false)}, want: callout.ErrOff},
		{name: "no opt-in predicate", gate: callout.Gate{SetupComplete: is(true)}, want: callout.ErrOff},
		{name: "opt-in unreadable", gate: callout.Gate{SetupComplete: is(true), Enabled: failing}, want: errRead},
		{name: "open", gate: callout.Gate{SetupComplete: is(true), Enabled: is(true)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.gate.Open()
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("Open = %v; want %v", err, tc.want)
			}
		})
	}
}

// The gate holds at the dialer: a closed gate attempts no connection, even
// for a caller that never asked Open, and the predicates are re-read on every
// connection.
func TestTransportGatesTheDialer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)

	var dials atomic.Int64
	var d net.Dialer
	base := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		return d.DialContext(ctx, network, addr)
	}}
	var setup, enabled atomic.Bool
	gate := callout.Gate{
		SetupComplete: func() (bool, error) { return setup.Load(), nil },
		Enabled:       func() (bool, error) { return enabled.Load(), nil },
	}
	client := &http.Client{Transport: gate.Transport(base)}
	get := func() error {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			err = resp.Body.Close()
		}
		return err
	}

	for _, step := range []struct {
		name           string
		setup, enabled bool
		want           error
		wantDials      int64
	}{
		{name: "fresh install, updates on", enabled: true, want: callout.ErrSetupPending},
		{name: "claimed, updates off", setup: true, want: callout.ErrOff},
		{name: "claimed, updates on", setup: true, enabled: true, wantDials: 1},
		{name: "turned off again, idle connection kept", setup: true, want: callout.ErrOff, wantDials: 1},
		{name: "turned on again", setup: true, enabled: true, wantDials: 2},
	} {
		setup.Store(step.setup)
		enabled.Store(step.enabled)
		err := get()
		if step.want == nil && err != nil || step.want != nil && !errors.Is(err, step.want) {
			t.Fatalf("%s: GET = %v; want %v", step.name, err, step.want)
		}
		if n := dials.Load(); n != step.wantDials {
			t.Fatalf("%s: dialer attempted %d connections; want %d", step.name, n, step.wantDials)
		}
	}
}

// TLS is layered over the gated dialer: a base TLS dial hook is never used.
func TestTransportClearsTheTLSDialHook(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	base, ok := srv.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("the test server's transport is not an *http.Transport")
	}
	var hooked atomic.Int64
	base.DialTLSContext = func(context.Context, string, string) (net.Conn, error) {
		hooked.Add(1)
		return nil, errors.New("bypassed")
	}
	client := &http.Client{Transport: callout.Gate{SetupComplete: is(true), Enabled: is(true)}.Transport(base)}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET through an open gate = %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if hooked.Load() != 0 {
		t.Fatal("the base TLS dial hook ran")
	}
}

func TestTransportWithoutBase(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	t.Setenv("HTTP_PROXY", "")
	tr := callout.Gate{SetupComplete: is(true), Enabled: is(true)}.Transport(nil)
	t.Cleanup(tr.CloseIdleConnections)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatalf("GET through an open gate with no base = %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
}
