// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

// errNoCertificateBlock is returned when PEM data holds no CERTIFICATE block.
var errNoCertificateBlock = errors.New("no CERTIFICATE block in PEM data")

// Fingerprint is the SHA-256 of a DER certificate as colon-separated uppercase
// hex pairs, the form browsers and `openssl x509 -fingerprint -sha256` show.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	pairs := make([]string, len(sum))
	for i, b := range sum {
		pairs[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(pairs, ":")
}

// FingerprintChain is the [Fingerprint] of the certificate a person trusts and
// compares for a served chain ([Anchor]), given as DER, server certificate
// first. A chain that does not parse gives its first certificate's.
func FingerprintChain(chain [][]byte) string {
	certs := make([]*x509.Certificate, len(chain))
	for i, der := range chain {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return Fingerprint(chain[0])
		}
		certs[i] = cert
	}
	return Fingerprint(Anchor(certs).Raw)
}

// FingerprintPEM is [FingerprintChain] for the CERTIFICATE blocks in pemData,
// after confirming each parses as an X.509 certificate.
func FingerprintPEM(pemData []byte) (string, error) {
	var certs []*x509.Certificate
	for rest := pemData; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return "", fmt.Errorf("parse certificate: %w", err)
		}
		certs = append(certs, cert)
	}
	if len(certs) == 0 {
		return "", errNoCertificateBlock
	}
	return Fingerprint(Anchor(certs).Raw), nil
}

// FingerprintFile is [FingerprintPEM] for the file at path: the fingerprint a
// listener built from that file reports.
func FingerprintFile(path string) (string, error) {
	root, err := opendir.Folder(filepath.Dir(path))
	if err != nil {
		return "", fmt.Errorf("read certificate: %w", err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(filepath.Base(path))
	if err != nil {
		return "", fmt.Errorf("read certificate: %w", err)
	}
	return FingerprintPEM(data)
}
