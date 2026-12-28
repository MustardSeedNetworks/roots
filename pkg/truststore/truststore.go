// SPDX-License-Identifier: BUSL-1.1

// Package truststore installs and removes a PEM-encoded X.509 certificate in
// the host operating system's root trust store, and carries the whole
// `install-ca` command behind it: locate the installed certificate, validate
// it, trust it, and tell the operator exactly what was trusted.
//
// Seed, stem and niac each carried a copy of this code. It lives here once;
// a product keeps only its policy (its name, port, per-OS install directories
// and help text) and passes it in. [CLI] is the subcommand itself: its flags
// (--cert, --uninstall, --print-fingerprint), the choice of action, and, for a
// product whose certificate is in the operator's own data directory, the
// administrator command an unprivileged run prints.
//
// # Trust store
//
// The implementation is intentionally small: on macOS and Linux it shells out to
// the platform utility that is already required to maintain the trust store (the
// same approach mkcert takes), and on Windows it calls the system's own
// functions. That keeps error reporting under our control and avoids pulling in
// mkcert's command-line surface.
//
//   - macOS: `security add-trusted-cert -d -k /Library/Keychains/System.keychain`
//   - Linux (Debian/Ubuntu): `update-ca-certificates`, cert copied into
//     /usr/local/share/ca-certificates/.
//   - Linux (RHEL/Fedora): `update-ca-trust extract`, cert copied into
//     /etc/pki/ca-trust/source/anchors/.
//   - Linux (Arch): `trust extract-compat`, cert copied into
//     /etc/ca-certificates/trust-source/anchors/.
//   - Linux (openSUSE): `update-ca-certificates`, cert copied into
//     /usr/share/pki/trust/anchors/.
//   - Windows: the LocalMachine ROOT store, through crypt32. Starts no program;
//     requires an administrator.
//
// NSS, Firefox and Chrome per-user trust stores are out of scope: they need
// libnss3-tools and per-profile installation.
//
// On Linux the anchor file is named "<name>-root" plus the distribution's
// suffix, where name is the product name passed to [Install]. Two products
// installed on one host therefore never overwrite each other's anchor.
//
// # install-ca
//
// [InstallCA], [UninstallCA] and [PrintFingerprint] are the command bodies.
// The product's CLI builds a [CAOptions], calls one of them with os.Stdout,
// and prints a returned error to stderr. Every error says what happened, why
// and the next step. The certificate is located with the same
// [httpserver.Locator] the daemon uses to choose its certificate directory,
// so the CLI and the daemon cannot disagree about which file is "the
// certificate", whatever directory the command is run from.
package truststore

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// Result describes the outcome of an Install or Uninstall call. It is
// returned even on failure so the caller can show partial progress: which
// stores were touched and which were skipped.
type Result struct {
	// Stores is the list of trust stores that were modified (or attempted).
	Stores []string
	// Skipped lists trust stores that could not be modified (missing tool,
	// unsupported distribution, etc.) along with the reason.
	Skipped []string
	// Elsewhere says why the certificate is still trusted after its removal: a
	// part of the trust store that is not this computer's own holds it as well.
	Elsewhere string
}

// ErrUnsupportedPlatform is returned when the host OS is not one of the
// supported targets.
var ErrUnsupportedPlatform = errors.New("trust store install is not supported on this platform")

// ErrInvalidCertificate is returned when the file at the given path is not a
// PEM-encoded X.509 certificate that the standard library can parse.
var ErrInvalidCertificate = errors.New("file is not a valid PEM-encoded X.509 certificate")

var errExtraData = fmt.Errorf("%w: more than one certificate, or data after it, and not a certificate with the "+
	"authority a product generated for it", ErrInvalidCertificate)

// ErrInvalidName is returned when the product name cannot be used as part of
// a file name.
var ErrInvalidName = errors.New("product name must be a plain file-name component")

// certData is a certificate read and parsed exactly once. The parsed form is
// what gets fingerprinted and shown to the operator; pem is the canonical
// encoding of that same DER, and is the only thing any platform backend
// installs. Fingerprinting one parse while installing the raw file would let a
// file that two parsers read differently (extra blocks, trailing data)
// install something other than what was shown.
type certData struct {
	cert *x509.Certificate
	pem  []byte
}

// ValidateCertFile reads the file at path and returns the certificate in it to
// trust: the only one, or the authority of the pair a product generated
// ([httpserver.Anchor]). A file with any other PEM block or trailing data wraps
// [ErrInvalidCertificate].
func ValidateCertFile(path string) (*x509.Certificate, error) {
	cd, err := loadCert(path)
	if err != nil {
		return nil, err
	}
	return cd.cert, nil
}

func loadCert(path string) (certData, error) {
	data, err := readCertFile(path)
	if err != nil {
		return certData{}, err
	}
	return parseCert(data)
}

// readCertFile reads path through an [os.Root] scoped to its resolved parent
// directory, so the operator-supplied path is never handed to a bare
// [os.ReadFile].
func readCertFile(path string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: empty path", ErrInvalidCertificate)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, fmt.Errorf("read certificate: %w", err)
	}
	root, err := opendir.Folder(filepath.Dir(resolved))
	if err != nil {
		return nil, fmt.Errorf("read certificate: %w", err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(filepath.Base(resolved))
	if err != nil {
		return nil, fmt.Errorf("read certificate: %w", err)
	}
	return data, nil
}

// parseCert accepts one CERTIFICATE block, or the server certificate and
// authority [httpserver.SelfSignedCertificate] generates, of which it returns
// the authority; and nothing but whitespace after them.
func parseCert(data []byte) (certData, error) {
	chain, err := parseChain(data)
	if err != nil {
		return certData{}, err
	}
	cert := httpserver.Anchor(chain)
	if len(chain) > 2 || (len(chain) == 2 && cert == chain[0]) {
		return certData{}, errExtraData
	}
	return certData{
		cert: cert,
		pem:  pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}),
	}, nil
}

// parseChain reads data as PEM certificates and nothing else, at least one.
func parseChain(data []byte) ([]*x509.Certificate, error) {
	var chain []*x509.Certificate
	for len(chain) == 0 || len(bytes.TrimSpace(data)) != 0 {
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" {
			if len(chain) > 0 {
				return nil, errExtraData
			}
			return nil, ErrInvalidCertificate
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidCertificate, err)
		}
		chain, data = append(chain, cert), rest
	}
	return chain, nil
}

// Install adds the certificate at certPath to the host's root trust store.
// name is the product name ("seed"); on Linux it names the anchor file. The
// platform utilities usually need root, so callers run the command under sudo
// (or an elevated shell on Windows) rather than re-implementing privilege
// escalation here.
func Install(ctx context.Context, name, certPath string) (Result, error) {
	cd, err := prepare(name, certPath)
	if err != nil {
		return Result{}, err
	}
	return installPlatform(ctx, name, cd)
}

// Uninstall removes the certificate at certPath from the host's root trust
// store. Cert identity is exact on every platform: macOS matches the SHA-256 hash
// of the certificate, Windows its bytes, and Linux the anchor file named from
// name, and only when it holds the same certificate.
func Uninstall(ctx context.Context, name, certPath string) (Result, error) {
	cd, err := prepare(name, certPath)
	if err != nil {
		return Result{}, err
	}
	return uninstallPlatform(ctx, name, cd)
}

func prepare(name, certPath string) (certData, error) {
	if err := checkName(name); err != nil {
		return certData{}, err
	}
	return loadCert(certPath)
}

func checkName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return nil
}

// trimError shortens combined-output blobs so error messages stay readable
// when surfaced to the operator.
func trimError(out []byte) string {
	s := strings.TrimSpace(string(out))
	const maxLen = 400
	if len(s) > maxLen {
		s = s[:maxLen] + "…"
	}
	return s
}

// parseCerts reads every CERTIFICATE block in data whose subject common name
// is commonName, skipping blocks that do not parse.
func parseCerts(data []byte, commonName string) []certData {
	var out []certData
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return out
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || cert.Subject.CommonName != commonName {
			continue
		}
		out = append(out, certData{cert: cert, pem: pem.EncodeToMemory(block)})
	}
}
