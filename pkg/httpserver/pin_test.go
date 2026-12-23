// SPDX-License-Identifier: BUSL-1.1

package httpserver_test

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

func TestPinnedPeer(t *testing.T) {
	cert, err := httpserver.SelfSignedCertificate(httpserver.CertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	server, authority := chain(t, cert)
	other, err := httpserver.SelfSignedCertificate(httpserver.CertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stranger, _ := chain(t, other)
	served := tls.ConnectionState{PeerCertificates: []*x509.Certificate{server, authority}}
	// The authority is public, so anyone can send it along.
	borrowed := tls.ConnectionState{PeerCertificates: []*x509.Certificate{stranger, authority}}
	alone := tls.ConnectionState{PeerCertificates: []*x509.Certificate{server}}
	pin := httpserver.Fingerprint(authority.Raw)
	tests := []struct {
		name    string
		pin     string
		state   tls.ConnectionState
		wantErr bool
	}{
		{name: "authority", pin: pin, state: served},
		{name: "certificate without its authority", pin: httpserver.Fingerprint(server.Raw), state: alone},
		{name: "authority beside a certificate it did not sign", pin: pin, state: borrowed, wantErr: true},
		{name: "mismatch", pin: httpserver.Fingerprint([]byte("another certificate")), state: served, wantErr: true},
		{name: "empty pin", pin: "", state: served, wantErr: true},
		{name: "no certificates", pin: pin, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := httpserver.PinnedPeer(tt.pin)(tt.state)
			if tt.wantErr != errors.Is(err, httpserver.ErrPinMismatch) || (!tt.wantErr && err != nil) {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// The config trusts the pinned certificate over a name it does not carry,
// and refuses any other certificate before a request is written.
func TestPinnedClientConfig(t *testing.T) {
	var requests int
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests++ }))
	t.Cleanup(server.Close)
	// The test certificate names 127.0.0.1, not localhost.
	url := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	get := func(pin string) error {
		client := &http.Client{Transport: &http.Transport{TLSClientConfig: httpserver.PinnedClientConfig(pin)}}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}

	if err := get(httpserver.Fingerprint(server.Certificate().Raw)); err != nil {
		t.Fatalf("pinned certificate refused: %v", err)
	}
	if err := get(httpserver.Fingerprint([]byte("another certificate"))); !errors.Is(err, httpserver.ErrPinMismatch) {
		t.Fatalf("other certificate: err = %v, want ErrPinMismatch", err)
	}
	// An empty pin, as from a descriptor that lost its fingerprint, fails
	// closed: the config builds but trusts no certificate at all.
	if err := get(""); !errors.Is(err, httpserver.ErrPinMismatch) {
		t.Fatalf("empty pin: err = %v, want ErrPinMismatch", err)
	}
	if requests != 1 {
		t.Errorf("requests reaching the server = %d, want 1 (none from the refused connections)", requests)
	}
}
