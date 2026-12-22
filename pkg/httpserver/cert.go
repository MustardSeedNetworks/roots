// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// certValidity is how long a generated self-signed certificate lasts. One year
// matches what every product already issued; a developer certificate that
// outlives the machine is not a feature.
const certValidity = 365 * 24 * time.Hour

// CertOptions describes the certificate and authority [EnsureCertificate]
// generates when no operator certificate is configured.
type CertOptions struct {
	// CommonName is the authority's subject CN, the name a trust store lists.
	// Empty means "localhost".
	CommonName string

	// DNSNames are the names the certificate must cover, beyond the loopback
	// IP SANs that are always present. Empty means "localhost".
	DNSNames []string

	// IPAddresses are addresses the certificate must cover beyond loopback:
	// the specific address a daemon binds when it binds only one, which is
	// then the address it publishes. Unspecified and multicast addresses are
	// refused, since neither names a server.
	IPAddresses []net.IP

	// Dir tunes how the directories holding the certificate and key are
	// secured. Services that run as a dedicated account add it to
	// Dir.ExtraTrustedSIDs so replacing the directory's access control does
	// not lock that account out; Dir.Files is not used here.
	Dir securedir.Options
}

// SelfSignedCertificate generates, in memory, a server certificate and the
// authority that signed it. The result's chain holds both, server certificate
// first, so a handshake sends both and a person who trusts the authority gets
// no warning.
//
// They are two certificates because Firefox refuses a server certificate that
// is itself an authority, even one the person imported (#716).
//
// The authority's key is never written or returned: it signs this one server
// certificate and is gone, so a trusted authority can vouch for nothing else,
// whoever gets the files. It is limited all the same: critical name
// constraints permit exactly the DNS names and addresses the server
// certificate covers, a path length of zero forbids it from signing another
// authority, and its key may only sign certificates. The server certificate
// is for server authentication alone, and both expire together.
//
// Keys are ECDSA P-256: the handshake is materially cheaper than RSA-4096 and
// generating one does not stall a first start on a small box.
func SelfSignedCertificate(opts CertOptions) (tls.Certificate, error) {
	certPEM, keyPEM, err := selfSignedPEM(opts)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

// EnsureCertificate returns the certificate at certPath/keyPath, generating a
// self-signed pair there when the files are missing, unreadable as a pair, or
// no longer cover what opts asks for.
//
// An existing pair is trusted only if it comes from directories and files that
// pass [securedir.Verify] (trusted owner, no links, nothing writable by an
// untrusted principal), read through [securedir.OpenFile] and parsed from the
// bytes that were read. A pair that fails that is not loaded: it is replaced
// with a freshly generated one, and the log says why. A directory that cannot
// be taken over (a link, an untrusted owner, untrusted content) is an error
// instead, since replacing the pair there would not make it safe.
//
// The coverage check is why this is not "if the file exists, use it": niac
// learned that a certificate generated before loopback IP SANs were added
// keeps being reused and keeps failing the browser. A certificate that does
// not cover the names the daemon advertises is not usable, whatever its age.
//
// Every pair it writes is logged with the reason, the expiry and the
// fingerprint. A replacement is a warning: an operator who installed the
// previous certificate in a trust store gets a browser warning until they
// install this one, and the log is the only place that can tell them why.
// A nil logger logs nothing, as with [Bind].
func EnsureCertificate(logger *slog.Logger, certPath, keyPath string, opts CertOptions) (tls.Certificate, error) {
	cert, _, err := ensureCertificate(logger, certPath, keyPath, opts)
	return cert, err
}

// ensureCertificate is [EnsureCertificate], also returning the resolved pair
// a [Listener] reloads through.
func ensureCertificate(logger *slog.Logger, certPath, keyPath string, opts CertOptions) (tls.Certificate, managedPair, error) {
	pair, err := prepareManagedPair(certPath, keyPath, opts)
	if err != nil {
		return tls.Certificate{}, managedPair{}, err
	}
	cert, err := pair.ensure(logger, certPath, keyPath)
	return cert, pair, err
}

func (p managedPair) ensure(logger *slog.Logger, certPath, keyPath string) (tls.Certificate, error) {
	existing, keyPEM, reason := p.loadExisting()
	if reason == "" {
		if refreshErr := refreshKeyDescriptor(logger, p.keyPath, keyPEM, p.keyOpts); refreshErr != nil {
			return tls.Certificate{}, refreshErr
		}
		return existing, nil
	}

	certPEM, newKeyPEM, genErr := selfSignedPEM(p.opts)
	if genErr != nil {
		return tls.Certificate{}, genErr
	}
	for _, dir := range uniqueDirs(p.certPath, p.keyPath) {
		if ensureErr := securedir.Ensure(dir, p.dirOpts); ensureErr != nil {
			return tls.Certificate{}, fmt.Errorf("secure certificate directory %s: %w", dir, ensureErr)
		}
	}
	if writeErr := securedir.WriteFile(p.certPath, certPEM, p.dirOpts); writeErr != nil {
		return tls.Certificate{}, fmt.Errorf("write certificate %s: %w", certPath, writeErr)
	}
	if writeErr := securedir.WriteFile(p.keyPath, newKeyPEM, p.keyOpts); writeErr != nil {
		return tls.Certificate{}, fmt.Errorf("write private key %s: %w", keyPath, writeErr)
	}

	cert, pairErr := tls.X509KeyPair(certPEM, newKeyPEM)
	if pairErr != nil {
		return tls.Certificate{}, pairErr
	}
	if logger != nil {
		logGenerated(logger, cert, certPath, reason)
	}
	return cert, nil
}

// managedPair is a self-signed pair's location and trust options, resolved
// once: [EnsureCertificate] loads or writes through it, and [Listener] reloads
// through it without writing.
type managedPair struct {
	certPath, keyPath string // resolved by securedir.Canonical
	dirOpts, keyOpts  securedir.Options
	opts              CertOptions
	ips               []net.IP
}

func prepareManagedPair(certPath, keyPath string, opts CertOptions) (managedPair, error) {
	ips, ipErr := ipAddresses(opts)
	if ipErr != nil {
		return managedPair{}, ipErr
	}
	dirOpts, optsErr := certDirOptions(opts.Dir)
	if optsErr != nil {
		return managedPair{}, optsErr
	}
	keyOpts := dirOpts
	keyOpts.ExcludeAdministrators = true

	// securedir never follows a link, so the paths are resolved once here; a
	// link an unprivileged user planted in them is an error, not a pair to use.
	certReal, resolveErr := resolvePath(certPath, dirOpts)
	if resolveErr != nil {
		return managedPair{}, resolveErr
	}
	keyReal, resolveErr := resolvePath(keyPath, dirOpts)
	if resolveErr != nil {
		return managedPair{}, resolveErr
	}
	return managedPair{certPath: certReal, keyPath: keyReal, dirOpts: dirOpts, keyOpts: keyOpts, opts: opts, ips: ips}, nil
}

// loadExisting loads the pair on disk if it is trusted and still covers what
// opts asks for; otherwise reason says why not.
func (p managedPair) loadExisting() (cert tls.Certificate, keyPEM []byte, reason string) {
	cert, keyPEM, reason = loadTrustedPair(p.certPath, p.keyPath, p.dirOpts, p.keyOpts)
	if reason == "" {
		reason = certificateProblem(cert, p.opts, p.ips)
	}
	return cert, keyPEM, reason
}

// reload loads the pair for [Listener]: exactly what a restart would accept
// without regenerating, and nothing is written.
func (p managedPair) reload() (tls.Certificate, error) {
	cert, _, reason := p.loadExisting()
	if reason == "" {
		reason = validityProblem(cert)
	}
	if reason != "" {
		return tls.Certificate{}, errors.New(reason)
	}
	return cert, nil
}

// resolvePath returns path with its directory resolved by securedir.Canonical.
func resolvePath(path string, opts securedir.Options) (string, error) {
	dir, err := securedir.Canonical(filepath.Dir(path), opts)
	if err != nil {
		return "", fmt.Errorf("resolve directory for %s: %w", path, err)
	}
	return filepath.Join(dir, filepath.Base(path)), nil
}

// refreshKeyDescriptor rewrites a loaded key whose descriptor predates the
// Administrators read-control ACE (Windows), with the same bytes, so the
// certificate and its fingerprint do not change. Without it an elevated
// console cannot verify the directory that holds the key. It logs once: the
// rewrite leaves nothing to do on the next start.
func refreshKeyDescriptor(logger *slog.Logger, keyPath string, keyPEM []byte, keyOpts securedir.Options) error {
	stale, err := securedir.NeedsAdminReadControl(keyPath, keyOpts)
	if err != nil || !stale {
		return err
	}
	if err = securedir.WriteFile(keyPath, keyPEM, keyOpts); err != nil {
		return fmt.Errorf("rewrite private key %s: %w", keyPath, err)
	}
	if logger != nil {
		logger.Info("private key descriptor updated: Administrators may read its permissions, not its content", "path", keyPath)
	}
	return nil
}

// loadTrustedPair loads an existing pair only from directories and files that
// pass securedir.Verify, reading both through securedir.OpenFile so a link is
// never followed, and parsing the bytes it read. The key is read with keyOpts,
// so one that grants Administrators more than read-control is not trusted. A
// pair that is missing, unreadable or fails verification is not trusted: the
// reason is returned and the caller regenerates (securedir.Ensure then refuses
// a directory it cannot take over, which is an error rather than a pair to
// load). An empty reason means cert is the loaded pair and keyPEM its key.
func loadTrustedPair(certPath, keyPath string, opts, keyOpts securedir.Options) (cert tls.Certificate, keyPEM []byte, reason string) {
	for _, dir := range uniqueDirs(certPath, keyPath) {
		verify := opts
		for _, path := range []string{certPath, keyPath} {
			if filepath.Dir(path) == dir {
				verify.Files = append(verify.Files, filepath.Base(path))
			}
		}
		if err := securedir.Verify(dir, verify); err != nil {
			return tls.Certificate{}, nil, untrustedReason(err)
		}
	}
	certPEM, err := readTrusted(certPath, opts)
	if err != nil {
		return tls.Certificate{}, nil, untrustedReason(err)
	}
	keyPEM, err = readTrusted(keyPath, keyOpts)
	if err != nil {
		return tls.Certificate{}, nil, untrustedReason(err)
	}
	cert, err = tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, nil, "unreadable: " + err.Error()
	}
	return cert, keyPEM, ""
}

func untrustedReason(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "missing"
	}
	return "untrusted: " + err.Error()
}

func readTrusted(path string, opts securedir.Options) ([]byte, error) {
	file, err := securedir.OpenFile(path, os.O_RDONLY, opts)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func uniqueDirs(paths ...string) []string {
	var dirs []string
	for _, path := range paths {
		if dir := filepath.Dir(path); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func logGenerated(logger *slog.Logger, cert tls.Certificate, certPath, reason string) {
	leaf, parseErr := x509.ParseCertificate(cert.Certificate[0])
	if parseErr != nil {
		return
	}
	attrs := []any{
		"cert_file", certPath,
		"reason", reason,
		"valid_until", leaf.NotAfter.UTC().Format(time.RFC3339),
		"sha256", FingerprintChain(cert.Certificate),
	}
	if reason == "missing" {
		logger.Info("generated self-signed TLS certificate", attrs...)
		return
	}
	logger.Warn("replaced self-signed TLS certificate; re-install it wherever the previous one was trusted", attrs...)
}

// certificateProblem reports why cert is no longer usable for opts — expired,
// an unconstrained CA from before name constraints, or not covering a name or
// address asked for — and "" when it still is.
func certificateProblem(cert tls.Certificate, opts CertOptions, ips []net.IP) string {
	if len(cert.Certificate) == 0 {
		return "no certificate in the file"
	}
	leaf, parseErr := x509.ParseCertificate(cert.Certificate[0])
	if parseErr != nil {
		return "unparsable: " + parseErr.Error()
	}
	if time.Now().After(leaf.NotAfter) {
		return "expired"
	}
	if leaf.IsCA {
		if err := CheckSelfSignedShape(leaf, ""); err != nil {
			return "a CA not limited to its own names (" + err.Error() + ")"
		}
	}
	for _, name := range names(opts) {
		if leaf.VerifyHostname(name) != nil {
			return "does not cover " + name
		}
	}
	for _, ip := range ips {
		if leaf.VerifyHostname(ip.String()) != nil {
			return "does not cover " + ip.String()
		}
	}
	return ""
}

func names(opts CertOptions) []string {
	if len(opts.DNSNames) == 0 {
		return []string{"localhost"}
	}
	return opts.DNSNames
}

// hostRanges is each address as a single-host range, for name constraints.
func hostRanges(ips []net.IP) []*net.IPNet {
	ranges := make([]*net.IPNet, 0, len(ips))
	for _, ip := range ips {
		bits := 8 * net.IPv6len
		if v4 := ip.To4(); v4 != nil {
			ip, bits = v4, 8*net.IPv4len
		}
		ranges = append(ranges, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	return ranges
}

func loopbackIPs() []net.IP {
	return []net.IP{net.IPv4(127, 0, 0, 1).To4(), net.IPv6loopback}
}

// ipAddresses is the loopback addresses followed by opts' own, each once and
// in its shortest form, so the SANs and the name constraints built from them
// match exactly.
func ipAddresses(opts CertOptions) ([]net.IP, error) {
	ips := loopbackIPs()
	for _, ip := range opts.IPAddresses {
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		switch {
		case len(ip) != net.IPv4len && len(ip) != net.IPv6len:
			return nil, fmt.Errorf("certificate IP address %v is not an address", []byte(ip))
		case ip.IsUnspecified() || ip.IsMulticast():
			return nil, fmt.Errorf("certificate IP address %s does not name a server", ip)
		}
		if !slices.ContainsFunc(ips, ip.Equal) {
			ips = append(ips, ip)
		}
	}
	return ips, nil
}

// selfSignedPEM is [SelfSignedCertificate] as files: certPEM is the server
// certificate followed by its authority, keyPEM the server certificate's key.
func selfSignedPEM(opts CertOptions) (certPEM, keyPEM []byte, err error) {
	ips, err := ipAddresses(opts)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	notBefore, notAfter := now.Add(-time.Hour), now.Add(certValidity)

	authorityKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate authority key: %w", err)
	}
	authority := &x509.Certificate{
		Subject:               pkix.Name{CommonName: commonName(opts)},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,

		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         names(opts),
		PermittedIPRanges:           hostRanges(ips),
	}
	authority, err = sign(authority, authority, &authorityKey.PublicKey, authorityKey)
	if err != nil {
		return nil, nil, fmt.Errorf("create authority: %w", err)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate key: %w", err)
	}
	server, err := sign(&x509.Certificate{
		// The organization keeps the subject apart from the authority's: a
		// certificate whose subject is its issuer reads as self-signed.
		Subject:               pkix.Name{Organization: []string{commonName(opts)}, CommonName: names(opts)[0]},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              names(opts),
		IPAddresses:           ips,
	}, authority, &key.PublicKey, authorityKey)
	if err != nil {
		return nil, nil, fmt.Errorf("create certificate: %w", err)
	}

	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal private key: %w", err)
	}
	for _, cert := range []*x509.Certificate{server, authority} {
		certPEM = append(certPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})...)
	}
	return certPEM, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), nil
}

// sign issues template from parent with a random serial number.
func sign(template, parent *x509.Certificate, pub *ecdsa.PublicKey, parentKey *ecdsa.PrivateKey) (*x509.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("generate serial: %w", err)
	}
	template.SerialNumber = serial
	der, err := x509.CreateCertificate(rand.Reader, template, parent, pub, parentKey)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

func commonName(opts CertOptions) string {
	if opts.CommonName == "" {
		return "localhost"
	}
	return opts.CommonName
}
