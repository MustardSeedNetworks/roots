// SPDX-License-Identifier: BUSL-1.1

package truststore_test

import (
	"bytes"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/truststore"
)

var anchorOpts = httpserver.CertOptions{CommonName: "probe.example", DNSNames: []string{"probe.example"}}

// writeAnchor writes the certificate the product would generate for opts.
func writeAnchor(t *testing.T, opts httpserver.CertOptions) string {
	t.Helper()
	pair, err := httpserver.SelfSignedCertificate(opts)
	if err != nil {
		t.Fatal(err)
	}
	var served []byte
	for _, der := range pair.Certificate {
		served = append(served, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	path := filepath.Join(t.TempDir(), "server.crt")
	if err = os.WriteFile(path, served, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNewDownload(t *testing.T) {
	t.Parallel()
	path := writeAnchor(t, anchorOpts)
	cert, err := truststore.ValidateCertFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		format      string
		body        []byte
		contentType string
		fileName    string
	}{
		{"macos", truststore.MobileConfig(cert, "Seed Probe"), truststore.MobileConfigContentType, "seedprobe.mobileconfig"},
		{"crt", truststore.PEM(cert), truststore.CertificateContentType, "seedprobe.crt"},
	} {
		d, err := truststore.NewDownload(path, anchorOpts, tc.format, "Seed Probe")
		if err != nil {
			t.Fatalf("%s: %v", tc.format, err)
		}
		if !bytes.Equal(d.Body, tc.body) || d.ContentType != tc.contentType || d.FileName != tc.fileName {
			t.Errorf("%s: got %s %q", tc.format, d.ContentType, d.FileName)
		}
	}
}

func TestNewDownloadRefuses(t *testing.T) {
	t.Parallel()
	anchor := writeAnchor(t, anchorOpts)
	for _, tc := range []struct {
		name   string
		path   string
		opts   httpserver.CertOptions
		format string
		want   error
	}{
		{"unknown format", anchor, anchorOpts, "pfx", truststore.ErrDownloadFormat},
		{"empty format", anchor, anchorOpts, "", truststore.ErrDownloadFormat},
		{"another host's certificate", anchor, httpserver.CertOptions{CommonName: "other.example"}, "crt", httpserver.ErrNotTrustable},
		{"a certificate the product did not generate", makeFixtureCert(t), anchorOpts, "macos", httpserver.ErrNotTrustable},
	} {
		if _, err := truststore.NewDownload(tc.path, tc.opts, tc.format, "NIAC"); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
	if _, err := truststore.NewDownload(filepath.Join(t.TempDir(), "missing.crt"), anchorOpts, "crt", "NIAC"); err == nil {
		t.Error("a missing certificate file was accepted")
	}
}

func TestDownloadWrite(t *testing.T) {
	t.Parallel()
	d, err := truststore.NewDownload(writeAnchor(t, anchorOpts), anchorOpts, "crt", "NIAC")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	d.Write(rec)
	res := rec.Result()
	for header, want := range map[string]string{
		"Content-Type":           truststore.CertificateContentType,
		"Content-Disposition":    `attachment; filename="niac.crt"`,
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := res.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if res.StatusCode != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), d.Body) {
		t.Fatalf("status %d, body %q", res.StatusCode, rec.Body.Bytes())
	}
}

func TestDownloadHandler(t *testing.T) {
	t.Parallel()
	anchor := writeAnchor(t, anchorOpts)
	foreign := writeAnchor(t, httpserver.CertOptions{CommonName: "other.example", DNSNames: []string{"other.example"}})
	missing := filepath.Join(t.TempDir(), "absent.crt")
	for _, tc := range []struct {
		name     string
		path     string
		query    string
		status   int
		code     apierr.Code
		field    string
		fileName string
	}{
		{name: "profile", path: anchor, query: "?format=macos", status: http.StatusOK, fileName: "probe.mobileconfig"},
		{name: "certificate", path: anchor, query: "?format=crt", status: http.StatusOK, fileName: "probe.crt"},
		{name: "no format", path: anchor, code: apierr.InvalidInput, field: "format"},
		{name: "unknown format", path: anchor, query: "?format=der", code: apierr.InvalidInput, field: "format"},
		{name: "operator certificate", path: foreign, query: "?format=crt", code: apierr.Precondition},
		{name: "unreadable", path: missing, query: "?format=crt", code: apierr.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var refused *apierr.Error
			h := truststore.DownloadHandler(truststore.DownloadRoute{
				Product:  "Probe",
				CertPath: func() string { return tc.path },
				Options:  anchorOpts,
				WriteError: func(w http.ResponseWriter, _ *http.Request, err error) {
					refused, _ = apierr.As(err)
					w.WriteHeader(http.StatusTeapot)
				},
				LogHint: "Run `probe logs`.",
			})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/certificate"+tc.query, nil))

			if tc.code == "" {
				if rec.Code != tc.status || refused != nil {
					t.Fatalf("status %d, refusal %v; want %d", rec.Code, refused, tc.status)
				}
				if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="`+tc.fileName+`"` {
					t.Errorf("Content-Disposition = %q", got)
				}
				return
			}
			if refused == nil || refused.Code != tc.code || refused.Field != tc.field {
				t.Fatalf("refusal = %+v; want code %s field %q", refused, tc.code, tc.field)
			}
			if tc.code == apierr.Internal && refused.Hint != "Run `probe logs`." {
				t.Errorf("internal hint = %q; want the product's log hint", refused.Hint)
			}
		})
	}
}

// A file is one certificate, or a certificate with the authority that signed
// it. Two unrelated certificates leave it unclear which one would be trusted.
func TestValidateCertFileReturnsTheAuthorityOnlyForItsOwnCertificate(t *testing.T) {
	t.Parallel()
	pair := writeAnchor(t, anchorOpts)
	other := writeAnchor(t, anchorOpts)
	blocks := func(path string) (server, authority []byte) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		block, rest := pem.Decode(data)
		return pem.EncodeToMemory(block), rest
	}
	server, authority := blocks(pair)
	_, stranger := blocks(other)

	for _, tt := range []struct {
		name string
		data []byte
		want []byte
	}{
		{"generated pair", slices.Concat(server, authority), authority},
		{"authority alone", authority, authority},
		{"someone else's authority", slices.Concat(server, stranger), nil},
		{"a third certificate", slices.Concat(server, authority, stranger), nil},
		{"trailing data", slices.Concat(server, authority, []byte("x")), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "server.crt")
			if err := os.WriteFile(path, tt.data, 0o600); err != nil {
				t.Fatal(err)
			}
			cert, err := truststore.ValidateCertFile(path)
			if tt.want == nil {
				if !errors.Is(err, truststore.ErrInvalidCertificate) {
					t.Fatalf("err = %v, want ErrInvalidCertificate", err)
				}
				return
			}
			if err != nil || !bytes.Equal(truststore.PEM(cert), tt.want) {
				t.Errorf("err = %v; got a certificate other than the authority", err)
			}
		})
	}
}
