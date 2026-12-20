// SPDX-License-Identifier: BUSL-1.1

package fleet

import (
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSystemRootsRereadsTheBundle(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	bundle := filepath.Join(t.TempDir(), "bundle.pem")
	useBundles(t, bundle)

	if err := os.WriteFile(bundle, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	empty, err := systemRoots()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Certificate().Verify(x509Opts(empty)); err == nil {
		t.Fatal("an empty bundle trusted the server")
	}

	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(bundle, block, 0o600); err != nil {
		t.Fatal(err)
	}
	updated, err := systemRoots()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Certificate().Verify(x509Opts(updated)); err != nil {
		t.Fatalf("a CA added to the bundle after start was not seen: %v", err)
	}
}

func TestSystemRootsWithoutABundle(t *testing.T) {
	useBundles(t, filepath.Join(t.TempDir(), "missing.pem"))
	if _, err := systemRoots(); err == nil {
		t.Fatal("systemRoots succeeded with no bundle")
	}
}

func x509Opts(pool *x509.CertPool) x509.VerifyOptions {
	return x509.VerifyOptions{Roots: pool, DNSName: "example.com"}
}

func useBundles(t *testing.T, files ...string) {
	t.Helper()
	old := bundles
	t.Cleanup(func() { bundles = old })
	bundles = files
}
