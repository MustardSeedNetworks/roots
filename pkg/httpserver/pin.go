// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
)

// ErrPinMismatch reports a peer whose certificate is not the pinned one, or a
// connection with no certificate or no pin to check it against.
var ErrPinMismatch = errors.New("the peer certificate does not match the pinned fingerprint")

// PinnedPeer returns a [tls.Config] VerifyConnection hook that accepts a
// connection only when the peer's [Anchor] has fingerprint pin, in
// [Fingerprint]'s form: the certificate it serves, or the authority that signed
// it. An empty pin refuses every connection.
//
// It is for a product's own command line talking to its daemon on the same
// host, where the daemon publishes [Listener.Fingerprint] in a file only its
// account can read. The pin replaces the chain and hostname checks rather than
// adding to them: an operator's certificate names the host as the network knows
// it, not the loopback address the command line dials. A peer that sends the
// pinned authority beside a certificate it did not sign is judged by that
// certificate, and refused.
func PinnedPeer(pin string) func(tls.ConnectionState) error {
	return func(state tls.ConnectionState) error {
		if pin == "" || len(state.PeerCertificates) == 0 {
			return ErrPinMismatch
		}
		served := Fingerprint(Anchor(state.PeerCertificates).Raw)
		if subtle.ConstantTimeCompare([]byte(served), []byte(pin)) != 1 {
			return fmt.Errorf("%w (served %s)", ErrPinMismatch, served)
		}
		return nil
	}
}

// PinnedClientConfig is a client [tls.Config] that trusts exactly the peer with
// fingerprint pin (see [PinnedPeer]), at TLS 1.2 or later.
func PinnedClientConfig(pin string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// #nosec G402 -- chain and hostname checks are replaced by PinnedPeer's exact pin
		InsecureSkipVerify: true,
		VerifyConnection:   PinnedPeer(pin),
	}
}
