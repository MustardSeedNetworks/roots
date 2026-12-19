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

func gate(t *testing.T, setup, enabled func() (bool, error)) callout.Gate {
	t.Helper()
	g, err := callout.New(setup, enabled)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestNewRequiresBothPredicates(t *testing.T) {
	for _, tc := range []struct {
		name           string
		setup, enabled func() (bool, error)
	}{
		{"no setup predicate", nil, is(true)},
		{"no opt-in predicate", is(true), nil},
		{"neither", nil, nil},
	} {
		if _, err := callout.New(tc.setup, tc.enabled); !errors.Is(err, callout.ErrNoPredicate) {
			t.Errorf("%s: New = %v; want ErrNoPredicate", tc.name, err)
		}
	}
	if err := (callout.Gate{}).Open(); !errors.Is(err, callout.ErrSetupPending) || !errors.Is(err, callout.ErrNoPredicate) {
		t.Fatalf("zero Gate Open = %v; want closed with ErrNoPredicate", err)
	}
}

func TestOpenFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name           string
		setup, enabled func() (bool, error)
		want           []error
	}{
		{"setup pending", is(false), is(true), []error{callout.ErrSetupPending}},
		{"setup state unreadable", failing, is(true), []error{callout.ErrSetupPending, callout.ErrUnknown, errRead}},
		{"off", is(true), is(false), []error{callout.ErrOff}},
		{"opt-in unreadable", is(true), failing, []error{callout.ErrOff, callout.ErrUnknown, errRead}},
		{"open", is(true), is(true), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := gate(t, tc.setup, tc.enabled).Open()
			if len(tc.want) == 0 && err != nil {
				t.Fatalf("Open = %v; want open", err)
			}
			for _, w := range tc.want {
				if !errors.Is(err, w) {
					t.Fatalf("Open = %v; want %v in it", err, w)
				}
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
	g := gate(t,
		func() (bool, error) { return setup.Load(), nil },
		func() (bool, error) { return enabled.Load(), nil })
	client := &http.Client{Transport: g.Transport(base)}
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
	client := &http.Client{Transport: gate(t, is(true), is(true)).Transport(base)}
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
	tr := gate(t, is(true), is(true)).Transport(nil)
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
