// SPDX-License-Identifier: BUSL-1.1

//go:build !linux

package fleet

import "crypto/x509"

// systemRoots is nil: macOS and Windows verify through the platform verifier,
// which reads the live trust store on every handshake, so a CA install-ca adds
// later is seen without a restart.
func systemRoots() (*x509.CertPool, error) { return nil, nil }
