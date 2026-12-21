// SPDX-License-Identifier: BUSL-1.1

package httpserver_test

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

var fingerprintShape = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)

func writeCert(t *testing.T) (path string, leafDER []byte) {
	t.Helper()
	cert, err := httpserver.SelfSignedCertificate(httpserver.CertOptions{})
	if err != nil {
		t.Fatalf("SelfSignedCertificate: %v", err)
	}
	der := cert.Certificate[0]
	path = filepath.Join(t.TempDir(), "server.crt")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, der
}

func TestFingerprintFileMatchesIndependentDigest(t *testing.T) {
	path, der := writeCert(t)

	got, err := httpserver.FingerprintFile(path)
	if err != nil {
		t.Fatalf("FingerprintFile: %v", err)
	}
	if want := sha256Fingerprint(der); got != want {
		t.Errorf("FingerprintFile = %s, want %s", got, want)
	}
	if !fingerprintShape.MatchString(got) {
		t.Errorf("%q is not 32 colon-separated uppercase hex pairs", got)
	}
	if got != httpserver.Fingerprint(der) {
		t.Errorf("Fingerprint(der) disagrees with FingerprintFile")
	}
}

func TestFingerprintPEMUsesFirstCertificateBlock(t *testing.T) {
	path, der := writeCert(t)
	certPEM, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not a cert")})

	got, err := httpserver.FingerprintPEM(append(key, certPEM...))
	if err != nil {
		t.Fatalf("FingerprintPEM: %v", err)
	}
	if want := sha256Fingerprint(der); got != want {
		t.Errorf("FingerprintPEM = %s, want %s", got, want)
	}
}

func TestFingerprintPEMErrors(t *testing.T) {
	garbage := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("garbage")})
	for name, data := range map[string][]byte{
		"empty":            nil,
		"no certificate":   pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("k")}),
		"unparseable cert": garbage,
	} {
		t.Run(name, func(t *testing.T) {
			if fp, err := httpserver.FingerprintPEM(data); err == nil {
				t.Errorf("FingerprintPEM = %q, want an error", fp)
			}
		})
	}
	if _, err := x509.ParseCertificate([]byte("garbage")); err == nil {
		t.Fatal("test premise: garbage must not parse")
	}
}

func TestFingerprintFileMissing(t *testing.T) {
	if _, err := httpserver.FingerprintFile(filepath.Join(t.TempDir(), "absent.crt")); err == nil {
		t.Fatal("want an error for a missing file")
	}
}
