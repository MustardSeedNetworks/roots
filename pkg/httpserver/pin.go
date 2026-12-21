// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
)

// ErrPinMismatch reports a peer whose leaf certificate is not the pinned one,
// or a connection with no certificate or no pin to check it against.
var ErrPinMismatch = errors.New("the peer certificate does not match the pinned fingerprint")

// PinnedLeaf returns a [tls.Config] VerifyConnection hook that accepts a
// connection only when the peer's leaf certificate has fingerprint pin, in
// [Fingerprint]'s form. An empty pin refuses every connection.
//
// It is for a product's own command line talking to its daemon on the same
// host, where the daemon publishes the fingerprint of the certificate it
// serves in a file only its account can read. The pin replaces the chain and
// hostname checks rather than adding to them: an operator's certificate names
// the host as the network knows it, not the loopback address the command line
// dials, and a self-signed one chains to nothing. An exact match on the leaf
// is a stronger statement than either check makes.
func PinnedLeaf(pin string) func(tls.ConnectionState) error {
	return func(state tls.ConnectionState) error {
		if pin == "" || len(state.PeerCertificates) == 0 {
			return ErrPinMismatch
		}
		served := Fingerprint(state.PeerCertificates[0].Raw)
		if subtle.ConstantTimeCompare([]byte(served), []byte(pin)) != 1 {
			return fmt.Errorf("%w (served %s)", ErrPinMismatch, served)
		}
		return nil
	}
}

// PinnedClientConfig is a client [tls.Config] that trusts exactly the leaf
// certificate with fingerprint pin (see [PinnedLeaf]), at TLS 1.2 or later.
func PinnedClientConfig(pin string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// #nosec G402 -- chain and hostname checks are replaced by PinnedLeaf's exact leaf pin
		InsecureSkipVerify: true,
		VerifyConnection:   PinnedLeaf(pin),
	}
}
