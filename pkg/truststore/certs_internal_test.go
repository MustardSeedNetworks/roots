// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

func fingerprintOf(t *testing.T, data []byte) string {
	t.Helper()
	cd, err := parseCert(data)
	if err != nil {
		t.Fatal(err)
	}
	return Fingerprint(cd.cert)
}

// oldShapeCert is a self-signed CA of the kind releases before v0.29.2
// generated: the product's name, no name constraints.
func oldShapeCert(t *testing.T, commonName string, selfSigned bool) certData {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{SerialNumber: big.NewInt(9), Subject: pkix.Name{CommonName: commonName},
		NotBefore: fixedNow.Add(-time.Hour), NotAfter: fixedNow.Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, DNSNames: []string{"localhost"},
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	signer := key
	if !selfSigned {
		if signer, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			t.Fatal(err)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cd, err := parseCert(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	if err != nil {
		t.Fatal(err)
	}
	return cd
}

// writeCertWith writes the certificate the product generates under opts to dir
// and returns its PEM.
func writeCertWith(t *testing.T, dir string, opts httpserver.CertOptions) []byte {
	t.Helper()
	pair, err := httpserver.SelfSignedCertificate(opts)
	if err != nil {
		t.Fatal(err)
	}
	authority := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[1]})
	served := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}), authority...)
	if err = os.WriteFile(filepath.Join(dir, httpserver.DefaultCertFileName), served, 0o600); err != nil {
		t.Fatal(err)
	}
	return authority
}

// parsed is the trust store holding the certificate in data, or nothing.
func parsed(t *testing.T, data []byte) []certData {
	t.Helper()
	if data == nil {
		return nil
	}
	cd, err := parseCert(data)
	if err != nil {
		t.Fatal(err)
	}
	return []certData{cd}
}
