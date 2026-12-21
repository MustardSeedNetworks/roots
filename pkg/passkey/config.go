// SPDX-License-Identifier: BUSL-1.1

// Package passkey defines the shared passwordless WebAuthn policy, the
// process-local ceremony store and its browser cookies. Products own the
// routes, their authorization and browser sessions; pkg/credstore keeps a
// single-account product's credentials.
package passkey

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Config comes from trusted installation configuration, never request headers.
// An installation uses one canonical HTTPS origin and a host-specific RP ID.
type Config struct {
	RPID        string
	Origin      string
	DisplayName string
}

// ConfigFor is an installation's relying party: publicOrigin, the HTTPS
// origin operators browse to (the host its certificate names), when the
// operator configured one, else https://localhost on the port the daemon
// bound. The RP ID is the origin's host. A configured origin is used as given:
// [New] refuses one that is not a canonical HTTPS origin, or whose host is an
// IP address, and the product disables passkeys rather than fall back.
func ConfigFor(publicOrigin string, port int, displayName string) Config {
	origin := publicOrigin
	if origin == "" {
		host := "localhost"
		if port != standardHTTPSPort {
			host = net.JoinHostPort(host, strconv.Itoa(port))
		}
		origin = (&url.URL{Scheme: "https", Host: host}).String()
	}
	var rpID string
	if parsed, err := url.Parse(origin); err == nil {
		rpID = parsed.Hostname()
	}
	return Config{RPID: rpID, Origin: origin, DisplayName: displayName}
}

const standardHTTPSPort = 443

// New refuses ambiguous origins and does not fall back to localhost.
func New(cfg Config) (*Service, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	engine, err := webauthn.New(libraryConfig(cfg))
	if err != nil {
		return nil, err
	}
	return &Service{engine: engine}, nil
}

func validateConfig(cfg Config) error {
	origin, err := url.Parse(cfg.Origin)
	if err != nil || !validRPID(cfg.RPID) || strings.TrimSpace(cfg.DisplayName) == "" {
		return errors.New("passkey: invalid relying-party configuration")
	}
	if origin.Scheme != "https" || origin.Hostname() != cfg.RPID || origin.User != nil ||
		origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" ||
		strings.Contains(cfg.Origin, "#") || !validPort(origin) {
		return errors.New("passkey: require a canonical HTTPS origin matching the relying-party host")
	}
	return nil
}

func validRPID(id string) bool {
	if id == "" || len(id) > 253 || net.ParseIP(id) != nil {
		return false
	}
	for _, label := range strings.Split(id, ".") {
		if !validLabel(label) {
			return false
		}
	}
	return true
}

func validLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	return strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
}

func validPort(origin *url.URL) bool {
	if origin.Host == origin.Hostname() {
		return true
	}
	port, err := strconv.Atoi(origin.Port())
	return err == nil && port > 0 && port <= 65535 && strconv.Itoa(port) == origin.Port()
}

func libraryConfig(cfg Config) *webauthn.Config {
	required := true
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: CeremonyTimeout}
	return &webauthn.Config{
		RPID: cfg.RPID, RPDisplayName: cfg.DisplayName, RPOrigins: []string{cfg.Origin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementRequired, RequireResidentKey: &required,
			UserVerification: protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	}
}
