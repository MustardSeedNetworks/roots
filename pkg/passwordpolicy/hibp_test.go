// SPDX-License-Identifier: BUSL-1.1

package passwordpolicy_test

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/callout"
	"github.com/MustardSeedNetworks/roots/pkg/passwordpolicy"
)

// A passphrase that clears length and strength, so only the breach lookup
// decides the outcome.
const strongCandidate = "cobalt-harbor-lantern-97-quietly"

// candidateSHA1 is strongCandidate's SHA-1, computed outside Go so the test
// checks the hashing rather than repeating it.
const candidateSHA1 = "AFC8CD4DABD1599A30D0D6DEC2C5EF189D160E7C"

func claimed() (bool, error) { return true, nil }

// checker is a lookup against url on a claimed install.
func checker(t *testing.T, url string) passwordpolicy.HIBP {
	t.Helper()
	h, err := passwordpolicy.NewHIBP("product/test", claimed)
	if err != nil {
		t.Fatal(err)
	}
	h.Endpoint = url + "/range/"
	return h
}

func TestHIBPCount(t *testing.T) {
	digest := candidateSHA1
	prefix, suffix := digest[:5], digest[5:]

	for _, tc := range []struct {
		name      string
		handler   http.HandlerFunc
		wantCount int
		wantErr   bool
	}{
		{
			name: "found",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, "FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF:3\r\n%s:42\r\n", suffix)
			},
			wantCount: 42,
		},
		{
			name: "found, lower case",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, "%s:7", strings.ToLower(suffix))
			},
			wantCount: 7,
		},
		{
			name: "padding entry is not a hit",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, "%s:0\r\n", suffix)
			},
		},
		{
			name: "not found",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA:1\r\n\r\nnot-a-line\r\n")
			},
		},
		{
			name:    "server error",
			handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
			wantErr: true,
		},
		{
			name: "bad count",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, "%s:many\r\n", suffix)
			},
			wantErr: true,
		},
		{
			name: "oversized answer",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(strings.Repeat("A", 2<<20+1)))
			},
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/range/"+prefix {
					t.Errorf("path %q sends more than the 5-character prefix", r.URL.Path)
				}
				if r.Header.Get("User-Agent") != "product/test" || r.Header.Get("Add-Padding") != "true" {
					t.Errorf("headers %v", r.Header)
				}
				tc.handler(w, r)
			}))
			defer srv.Close()

			count, err := checker(t, srv.URL).Count(t.Context(), strongCandidate)
			if tc.wantErr {
				if !errors.Is(err, passwordpolicy.ErrBreachUnavailable) {
					t.Fatalf("err = %v, want ErrBreachUnavailable", err)
				}
				return
			}
			if err != nil || count != tc.wantCount {
				t.Fatalf("Count = %d, %v; want %d", count, err, tc.wantCount)
			}
		})
	}
}

func TestHIBPUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, err := checker(t, url).Count(t.Context(), strongCandidate); !errors.Is(err, passwordpolicy.ErrBreachUnavailable) {
		t.Fatalf("err = %v, want ErrBreachUnavailable", err)
	}
	bad := checker(t, "")
	bad.Endpoint = "://bad"
	if _, err := bad.Count(t.Context(), strongCandidate); !errors.Is(err, passwordpolicy.ErrBreachUnavailable) {
		t.Fatalf("bad endpoint: err = %v", err)
	}
	// A literal HIBP has no gated client, so it cannot call out.
	literal := passwordpolicy.HIBP{Endpoint: url + "/range/"}
	if _, err := literal.Count(t.Context(), strongCandidate); !errors.Is(err, callout.ErrNoPredicate) {
		t.Fatalf("literal HIBP: err = %v; want ErrNoPredicate", err)
	}
}

func TestNewHIBP(t *testing.T) {
	h, err := passwordpolicy.NewHIBP("product/1.0", claimed)
	if err != nil || h.Endpoint != passwordpolicy.HIBPEndpoint || h.UserAgent != "product/1.0" {
		t.Errorf("NewHIBP = %+v, %v", h, err)
	}
	if _, err := passwordpolicy.NewHIBP("product/1.0", nil); !errors.Is(err, callout.ErrNoPredicate) {
		t.Errorf("NewHIBP without a setup predicate = %v; want ErrNoPredicate", err)
	}
}

// The owner's rule: no callout until first-run setup completes, the opted-in
// breach lookup included. The setup/complete password check runs with the
// lookup configured and attempts no connection; it gets the local checks
// only. Once claimed, the same checker reaches the API.
func TestHIBPMakesNoConnectionBeforeSetupCompletes(t *testing.T) {
	var conns atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "0000000000000000000000000000000000A:0\r\n")
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)

	var setupDone atomic.Bool
	h, err := passwordpolicy.NewHIBP("product/test", func() (bool, error) { return setupDone.Load(), nil })
	if err != nil {
		t.Fatal(err)
	}
	h.Endpoint = srv.URL + "/range/"

	res, err := passwordpolicy.Check(t.Context(), strongCandidate, passwordpolicy.Context{Breach: h})
	if err != nil || res.BreachChecked || !errors.Is(res.BreachErr, callout.ErrSetupPending) {
		t.Fatalf("Check during setup = %+v, %v; want local checks only, lookup gated", res, err)
	}
	if n := conns.Load(); n != 0 {
		t.Fatalf("the breach API got %d connections before setup completed", n)
	}

	setupDone.Store(true)
	res, err = passwordpolicy.Check(t.Context(), strongCandidate, passwordpolicy.Context{Breach: h})
	if err != nil || !res.BreachChecked {
		t.Fatalf("Check once claimed = %+v, %v; want the lookup to run", res, err)
	}
	if conns.Load() == 0 {
		t.Fatal("the breach API got no connection once setup completed")
	}
}

// TestCheckWithHIBP runs the checker through Check: a hit rejects, an outage
// does not.
func TestCheckWithHIBP(t *testing.T) {
	suffix := candidateSHA1[5:]
	hit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, "%s:9\r\n", suffix)
	}))
	defer hit.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer down.Close()

	_, err := passwordpolicy.Check(t.Context(), strongCandidate, passwordpolicy.Context{Breach: checker(t, hit.URL)})
	var rej *passwordpolicy.Rejection
	if !errors.Is(err, passwordpolicy.ErrBreached) || !errors.As(err, &rej) || rej.BreachCount != 9 {
		t.Fatalf("breached password: err = %v", err)
	}

	res, err := passwordpolicy.Check(t.Context(), strongCandidate, passwordpolicy.Context{Breach: checker(t, down.URL)})
	if err != nil || res.BreachChecked || !errors.Is(res.BreachErr, passwordpolicy.ErrBreachUnavailable) {
		t.Fatalf("outage: res = %+v, err = %v", res, err)
	}
}
