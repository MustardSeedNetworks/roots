// SPDX-License-Identifier: BUSL-1.1

package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/buildinfo"
)

// product starts a TLS server answering /__version as name and returns its
// loopback port.
func product(t *testing.T, name, version string) int {
	t.Helper()
	srv := httptest.NewTLSServer(buildinfo.Handler(func() buildinfo.Info {
		return buildinfo.Info{Product: name, Version: version}.Resolve()
	}, nil))
	t.Cleanup(srv.Close)
	return portOf(t, srv.URL)
}

// stranger is a TLS server on the window that is not a fleet product.
func stranger(t *testing.T) int {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>not a product</html>"))
	}))
	t.Cleanup(srv.Close)
	return portOf(t, srv.URL)
}

// closedPort is a loopback port nothing listens on.
func closedPort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func portOf(t *testing.T, raw string) int {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func TestFind(t *testing.T) {
	seed, _ := Lookup(Seed)
	canonical := product(t, Seed, "v1.2.3")
	fallback := product(t, Seed, "v1.2.4")
	sibling := product(t, Stem, "v9.9.9")
	other := stranger(t)
	closed := closedPort(t)

	for _, tc := range []struct {
		name     string
		ports    []int
		wantPort int
		wantVer  string
	}{
		{name: "canonical port", ports: []int{canonical, closed}, wantPort: canonical, wantVer: "v1.2.3"},
		{name: "fallback port", ports: []int{closed, sibling, other, fallback}, wantPort: fallback, wantVer: "v1.2.4"},
		{name: "lowest matching port wins", ports: []int{canonical, fallback}, wantPort: canonical, wantVer: "v1.2.3"},
		{name: "sibling answering as the wrong product", ports: []int{sibling, other}},
		{name: "nothing running", ports: []int{closed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := find(t.Context(), probeClient, "127.0.0.1", seed, tc.ports)
			if tc.wantPort == 0 {
				if !errors.Is(err, ErrNotRunning) {
					t.Fatalf("find = %+v, %v; want ErrNotRunning", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("find: %v", err)
			}
			want := Instance{Product: Seed, DisplayName: "Seed", Port: tc.wantPort, Version: tc.wantVer}
			if got != want {
				t.Errorf("find = %+v, want %+v", got, want)
			}
		})
	}
}

func TestFindCancelled(t *testing.T) {
	seed, _ := Lookup(Seed)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := find(ctx, probeClient, "127.0.0.1", seed, []int{product(t, Seed, "v1")})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("find on a cancelled context = %v, want context.Canceled", err)
	}
}

func TestFindDoesNotFollowRedirects(t *testing.T) {
	target := product(t, Seed, "v1")
	srv := httptest.NewTLSServer(http.RedirectHandler(
		"https://127.0.0.1:"+strconv.Itoa(target)+buildinfo.Path, http.StatusFound))
	t.Cleanup(srv.Close)

	seed, _ := Lookup(Seed)
	if _, err := find(t.Context(), probeClient, "127.0.0.1", seed, []int{portOf(t, srv.URL)}); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("find through a redirect = %v, want ErrNotRunning", err)
	}
}

func TestFindRejectsInput(t *testing.T) {
	for _, tc := range []struct{ product, host string }{
		{product: "nope", host: "localhost"},
		{product: Seed, host: "example.com"},
		{product: Seed, host: "127.0.0.1:8443"},
		{product: Seed, host: ""},
	} {
		if _, err := Find(t.Context(), tc.product, tc.host); err == nil || errors.Is(err, ErrNotRunning) {
			t.Errorf("Find(%q, %q) = %v, want an input error", tc.product, tc.host, err)
		}
	}
}

func TestVersionDocIsBounded(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"version": string(make([]byte, maxVersionDoc)),
			"product": Seed,
		})
	}))
	t.Cleanup(srv.Close)
	if _, err := probe(t.Context(), probeClient, "127.0.0.1", portOf(t, srv.URL)); err == nil {
		t.Fatal("probe accepted a document past the size cap")
	}
}
