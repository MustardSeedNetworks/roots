// SPDX-License-Identifier: BUSL-1.1

package fleet

import (
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// bundles are the CA bundles update-ca-certificates and update-ca-trust write,
// the same files crypto/x509 reads, first match wins.
var bundles = []string{
	"/etc/ssl/certs/ca-certificates.crt",                // Debian, Ubuntu
	"/etc/pki/tls/certs/ca-bundle.crt",                  // Fedora, RHEL
	"/etc/ssl/ca-bundle.pem",                            // openSUSE
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", // RHEL 7+
	"/etc/ssl/cert.pem",                                 // Alpine
}

// systemRoots reads the bundle on every call. x509.SystemCertPool loads it
// once per process on Linux, so a daemon would never see a sibling installed
// (and its CA trusted) after it started.
func systemRoots() (*x509.CertPool, error) {
	for _, f := range bundles {
		pem, err := os.ReadFile(f)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("fleet: read trust store %s: %w", f, err)
		}
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(pem)
		return pool, nil
	}
	return nil, errors.New("fleet: no system CA bundle found")
}
