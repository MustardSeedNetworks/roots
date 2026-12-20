// SPDX-License-Identifier: BUSL-1.1

package fleet

import (
	"context"
	"crypto/x509"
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
func product(t *testing.T, name, version string) uint16 {
	t.Helper()
	srv := httptest.NewTLSServer(buildinfo.Handler(func() buildinfo.Info {
		return buildinfo.Info{Product: name, Version: version}.Resolve()
	}, nil))
	t.Cleanup(srv.Close)
	return portOf(t, srv.URL)
}

// trusting is a probe client whose trust store holds the certificate every
// httptest TLS server presents.
func trusting(t *testing.T) *http.Client {
	t.Helper()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return newProbeClient(pool)
}

// stranger is a TLS server on the window that is not a fleet product.
func stranger(t *testing.T) uint16 {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>not a product</html>"))
	}))
	t.Cleanup(srv.Close)
	return portOf(t, srv.URL)
}

// closedPort is a loopback port nothing listens on.
func closedPort(t *testing.T) uint16 {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).AddrPort().Port()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func portOf(t *testing.T, raw string) uint16 {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	return uint16(port)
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
		ports    []uint16
		wantPort uint16
		wantVer  string
	}{
		{name: "canonical port", ports: []uint16{canonical, closed}, wantPort: canonical, wantVer: "v1.2.3"},
		{name: "fallback port", ports: []uint16{closed, sibling, other, fallback}, wantPort: fallback, wantVer: "v1.2.4"},
		{name: "lowest matching port wins", ports: []uint16{canonical, fallback}, wantPort: canonical, wantVer: "v1.2.3"},
		{name: "sibling answering as the wrong product", ports: []uint16{sibling, other}},
		{name: "nothing running", ports: []uint16{closed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := find(t.Context(), trusting(t), "127.0.0.1", seed, tc.ports)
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

func TestFindUntrustedIsNotStopped(t *testing.T) {
	seed, _ := Lookup(Seed)
	nobody := newProbeClient(x509.NewCertPool())
	target := product(t, Seed, "v1")

	if _, err := find(t.Context(), nobody, "127.0.0.1", seed, []uint16{closedPort(t), target}); !errors.Is(err, ErrUnverified) {
		t.Fatalf("find against an untrusted certificate = %v, want ErrUnverified", err)
	}
	if _, err := find(t.Context(), nobody, "127.0.0.1", seed, []uint16{closedPort(t)}); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("find with nothing listening = %v, want ErrNotRunning", err)
	}
	if got, err := find(t.Context(), trusting(t), "127.0.0.1", seed, []uint16{target}); err != nil || got.Port != target {
		t.Fatalf("find with the CA trusted = %+v, %v; want port %d", got, err, target)
	}
}

func TestFindCancelled(t *testing.T) {
	seed, _ := Lookup(Seed)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := find(ctx, trusting(t), "127.0.0.1", seed, []uint16{product(t, Seed, "v1")})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("find on a cancelled context = %v, want context.Canceled", err)
	}
}

func TestFindDoesNotFollowRedirects(t *testing.T) {
	target := product(t, Seed, "v1")
	srv := httptest.NewTLSServer(http.RedirectHandler(
		"https://127.0.0.1:"+strconv.Itoa(int(target))+buildinfo.Path, http.StatusFound))
	t.Cleanup(srv.Close)

	seed, _ := Lookup(Seed)
	if _, err := find(t.Context(), trusting(t), "127.0.0.1", seed, []uint16{portOf(t, srv.URL)}); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("find through a redirect = %v, want ErrNotRunning", err)
	}
}

func TestFindRejectsInput(t *testing.T) {
	for _, tc := range []struct{ product, host string }{
		{product: "nope", host: "localhost"},
		{product: Seed, host: "example.com"},
		{product: Seed, host: "127.0.0.1:8443"},
		{product: Seed, host: ""},
		{product: Seed, host: "fe80::1%en0"},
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
	if _, err := probe(t.Context(), trusting(t), "127.0.0.1", portOf(t, srv.URL)); err == nil {
		t.Fatal("probe accepted a document past the size cap")
	}
}

func TestHostAddr(t *testing.T) {
	for host, want := range map[string]string{
		"localhost":  "127.0.0.1",
		"192.0.2.10": "192.0.2.10",
		"::1":        "::1",
	} {
		got, err := hostAddr(host)
		if err != nil || got.String() != want {
			t.Errorf("hostAddr(%q) = %v, %v; want %s", host, got, err, want)
		}
	}
}
