// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// installTimeout bounds the platform utilities (`security`,
// `update-ca-certificates`, `certutil`).
const installTimeout = 30 * time.Second

// CAOptions is everything a product tells install-ca. All of it is policy:
// roots supplies the mechanism.
type CAOptions struct {
	// Product is the lower-case product name ("seed"). It names the Linux
	// anchor file and appears in messages and the sudo hint.
	Product string

	// Locator finds the certificate. The daemon's certificate directory
	// comes from the same value; build it once and share it.
	Locator httpserver.Locator

	// Source, when set, supplies the certificate in place of Locator: the
	// path it was read from, which messages show and nothing opens again, and
	// its PEM bytes. It is for a product whose service account owns the
	// certificate directory, which Locator refuses because it trusts only
	// root and the caller: the product vets the file itself and install-ca
	// uses exactly the bytes it returns. An error wrapping
	// *httpserver.NotFoundError means the service has not generated a
	// certificate yet; any other error is reported as it is.
	Source func() (path string, pemBytes []byte, err error)

	// StartHint is the command that makes the service generate its
	// certificate ("seed web", "systemctl start seed"). It is the next step
	// when no certificate exists yet.
	StartHint string

	// Port is the HTTPS port the daemon serves on; it appears in the
	// verification command.
	Port int

	// Cert is how the product generates its certificate, the same
	// httpserver.CertOptions its listener uses. install-ca trusts only exactly
	// that certificate ([httpserver.CheckTrustAnchor]): its common name, this
	// host's names and addresses, and the constrained CA shape.
	Cert httpserver.CertOptions

	// Record, when its Dir is set, keeps the certificate install-ca trusted.
	// InstallCA then replaces the previously recorded root and records the
	// exact bytes it trusts before trusting them; UninstallCA removes the
	// recorded root, not whatever certificate the daemon serves by then.
	Record Record
}

// Error is a failure that says what happened, why, and what to do next.
// Error() renders all three, so a CLI prints err to stderr unchanged.
type Error struct {
	What string
	Why  string
	Next string
	Err  error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.What)
	if e.Why != "" {
		b.WriteString(": " + e.Why)
	}
	if e.Next != "" {
		b.WriteString("\nNext: " + e.Next)
	}
	return b.String()
}

// Unwrap returns the underlying cause.
func (e *Error) Unwrap() error { return e.Err }

// backend is the part of install-ca that touches the host. Tests replace it:
// on a CI runner (elevated on Windows) the real one would modify the machine.
type backend struct {
	install   func(ctx context.Context, name string, cd certData) (Result, error)
	uninstall func(ctx context.Context, name string, cd certData) (Result, error)
	// trusted lists the certificates in the trust store whose subject common
	// name is commonName.
	trusted func(ctx context.Context, name, commonName string) ([]certData, error)
}

var hostBackend = backend{install: installPlatform, uninstall: uninstallPlatform, trusted: trustedPlatform}

// InstallCA locates the product's certificate, validates it, trusts it in the
// OS root store and writes a summary of what it trusted to w: the path,
// subject, SANs, SHA-256 fingerprint, the trust store, and the command that
// proves the daemon serves the same certificate.
//
// A returned error is already complete (see [Error]); the caller prints it to
// stderr and exits non-zero.
func InstallCA(ctx context.Context, w io.Writer, opts CAOptions) error {
	return installCA(ctx, w, opts, hostBackend, time.Now)
}

// UninstallCA removes the product's certificate from the OS root store and
// reports what it removed.
func UninstallCA(ctx context.Context, w io.Writer, opts CAOptions) error {
	return uninstallCA(ctx, w, opts, hostBackend)
}

// PrintFingerprint writes the certificate's SHA-256 fingerprint to w, and
// nothing else, without changing the trust store.
func PrintFingerprint(w io.Writer, opts CAOptions) error {
	_, cd, err := load(opts)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, Fingerprint(cd.cert))
	return err
}

// Fingerprint is the certificate's SHA-256 digest as uppercase colon-separated
// hex, the form browsers display.
func Fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, len(sum)*3-1)
	for i, b := range sum {
		if i > 0 {
			out = append(out, ':')
		}
		out = append(out, digits[b>>4], digits[b&0x0f])
	}
	return string(out)
}

func installCA(ctx context.Context, w io.Writer, opts CAOptions, b backend, now func() time.Time) error {
	loc, cd, err := load(opts)
	if err != nil {
		return err
	}
	cert := cd.cert
	if cert.NotAfter.Before(now()) {
		return &Error{
			What: fmt.Sprintf("the certificate at %s expired on %s", loc.CertPath, cert.NotAfter.UTC().Format(time.DateOnly)),
			Why:  "an expired root is refused by every browser, so trusting it would change nothing",
			Next: fmt.Sprintf("delete %s and its key, start %s so it generates a new one, then run install-ca again", loc.CertPath, opts.StartHint),
		}
	}

	if err := httpserver.CheckTrustAnchor(cert, opts.Cert); err != nil {
		return &Error{
			What: fmt.Sprintf("refusing to trust %s", loc.CertPath),
			Why: "install-ca trusts only the certificate " + opts.Product + " generates for this host, " +
				"a CA limited to its own names, and this is not it: " + err.Error(),
			Next: fmt.Sprintf("restart %s so it replaces the certificate (roots v0.29.2 or later), then run install-ca again", opts.StartHint),
			Err:  err,
		}
	}

	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	if err = replaceRecorded(ctx, w, opts, cd, b); err != nil {
		return err
	}
	res, err := b.install(ctx, opts.Product, cd)
	if err != nil {
		return failure(opts, "trusting the certificate failed", err)
	}

	write(w, "Trusted %s\n", loc.CertPath)
	describe(w, cert, res)
	write(w, "\nVerify the running service serves this certificate (the fingerprints must match):\n")
	write(w, "  curl -sk https://localhost:%d/__version | jq -r .tlsFingerprint\n", opts.Port)
	return nil
}

func uninstallCA(ctx context.Context, w io.Writer, opts CAOptions, b backend) error {
	if opts.Record.Dir != "" {
		return uninstallRecorded(ctx, w, opts, b)
	}
	loc, cd, err := load(opts)
	if err != nil {
		return err
	}
	cert := cd.cert
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	res, err := b.uninstall(ctx, opts.Product, cd)
	if err != nil {
		return failure(opts, "removing the certificate from the trust store failed", err)
	}
	write(w, "Removed %s from the trust store\n", loc.CertPath)
	describe(w, cert, res)
	return nil
}

// replaceRecorded untrusts the root the record names, when it is not cd, then
// records cd. It runs after cd is validated and before cd is trusted, so the
// record always holds the bytes about to be trusted and a root is never
// trusted without one. A record it cannot read stops the install: replacing
// it would leave the root it names trusted with nothing pointing at it.
func replaceRecorded(ctx context.Context, w io.Writer, opts CAOptions, cd certData, b backend) error {
	if opts.Record.Dir == "" {
		return nil
	}
	prev, found, err := readRecord(opts)
	if err != nil {
		return err
	}
	switch {
	case !found:
		if _, err = removeUnrecorded(ctx, w, opts, b, cd.cert); err != nil {
			return err
		}
	case !bytes.Equal(prev.cert.Raw, cd.cert.Raw):
		if _, err = b.uninstall(ctx, opts.Product, prev); err != nil {
			return failure(opts, "removing the previously trusted certificate failed", err)
		}
		write(w, "Removed the previously trusted certificate (SHA-256 %s)\n", Fingerprint(prev.cert))
	}
	if err = opts.Record.Write(cd.pem); err != nil {
		return failure(opts, "recording the certificate to trust failed", err)
	}
	return nil
}

func uninstallRecorded(ctx context.Context, w io.Writer, opts CAOptions, b backend) error {
	if err := checkName(opts.Product); err != nil {
		return err
	}
	cd, found, err := readRecord(opts)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	if !found {
		removed, err := removeUnrecorded(ctx, w, opts, b, nil)
		if err == nil && removed == 0 {
			write(w, "Nothing to remove: no %s certificate is trusted on this host\n", opts.Product)
		}
		return err
	}
	res, err := b.uninstall(ctx, opts.Product, cd)
	if err != nil {
		return failure(opts, "removing the certificate from the trust store failed", err)
	}
	if err = opts.Record.Remove(); err != nil {
		return failure(opts, "removing the trust record failed", err)
	}
	write(w, "Removed the trusted %s certificate from the trust store\n", opts.Product)
	describe(w, cd.cert, res)
	return nil
}

// RemoveUnrecorded is the cleanup [InstallCA] and [UninstallCA] run when a
// product has no [Record], for a product that drives [Install] and
// [Uninstall] itself: it untrusts every trust-store certificate under
// commonName that the product could have generated (self-signed, that name
// as subject and issuer), except keep, and reports each one to w. It returns
// how many it removed. An empty commonName removes nothing.
func RemoveUnrecorded(ctx context.Context, w io.Writer, product, commonName string, keep *x509.Certificate) (int, error) {
	opts := CAOptions{Product: product, Cert: httpserver.CertOptions{CommonName: commonName}}
	return removeUnrecorded(ctx, w, opts, hostBackend, keep)
}

// removeUnrecorded untrusts every certificate the trust store holds under the
// product's common name that the product could have generated (self-signed,
// that name as subject and issuer), except keep. It runs only when there is
// no record: an install-ca from before records existed trusted the
// certificate of its day, possibly a CA without name constraints, and nothing
// else will ever remove it. The test is looser than [httpserver.CheckTrustAnchor]
// because it only ever takes trust away; a certificate it would remove is never
// one install-ca would trust. A product without its own common name gets no
// sweep, since "localhost" is shared with other tools.
func removeUnrecorded(ctx context.Context, w io.Writer, opts CAOptions, b backend, keep *x509.Certificate) (int, error) {
	if opts.Cert.CommonName == "" {
		return 0, nil
	}
	found, err := b.trusted(ctx, opts.Product, opts.Cert.CommonName)
	if errors.Is(err, ErrUnsupportedPlatform) {
		return 0, nil
	}
	if err != nil {
		return 0, failure(opts, "listing the trusted "+opts.Product+" certificates failed", err)
	}
	removed := 0
	for _, cd := range found {
		if !generatedBy(cd.cert, opts.Cert.CommonName) || (keep != nil && cd.cert.Equal(keep)) {
			continue
		}
		if _, err = b.uninstall(ctx, opts.Product, cd); err != nil {
			return removed, failure(opts, "removing a previously trusted certificate failed", err)
		}
		removed++
		write(w, "Removed a previously trusted %s certificate (SHA-256 %s)\n", opts.Product, Fingerprint(cd.cert))
	}
	return removed, nil
}

// generatedBy reports whether cert is self-signed under commonName: the
// subject and issuer are that name and its signature verifies with its own
// key. Any shape an earlier release generated passes; that is safe only for
// removing trust.
func generatedBy(cert *x509.Certificate, commonName string) bool {
	return cert.Subject.CommonName == commonName &&
		bytes.Equal(cert.RawIssuer, cert.RawSubject) &&
		cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) == nil
}

// readRecord reads the record, accepting only a certificate of the product's
// shape and common name. Host names are not compared: the record may predate
// a rename, and it must still be removable.
func readRecord(opts CAOptions) (certData, bool, error) {
	commonName := opts.Cert.CommonName
	if commonName == "" {
		commonName = "localhost"
	}
	accept := func(c *x509.Certificate) error { return httpserver.CheckSelfSignedShape(c, commonName) }
	pemBytes, cert, found, err := opts.Record.Read(accept)
	if err != nil {
		return certData{}, false, &Error{
			What: "refusing to use the trust record in " + opts.Record.Dir,
			Why:  err.Error(),
			Next: fmt.Sprintf("inspect %s; remove it only if you know which certificate it names, "+
				"and remove that certificate from the trust store yourself", opts.Record.Dir),
			Err: err,
		}
	}
	return certData{cert: cert, pem: pemBytes}, found, nil
}

// load locates the certificate and reads it once. Everything after this
// point (summary, fingerprint, install) uses the returned bytes, never the
// path again.
func load(opts CAOptions) (httpserver.Location, certData, error) {
	if err := checkName(opts.Product); err != nil {
		return httpserver.Location{}, certData{}, err
	}
	if opts.Source != nil {
		return loadFromSource(opts)
	}
	loc, err := opts.Locator.Find()
	if err != nil {
		return loc, certData{}, locateError(opts, err)
	}
	cd, err := loadCert(loc.CertPath)
	if err != nil {
		return loc, certData{}, unusableCert(loc.CertPath, err)
	}
	return loc, cd, nil
}

// loadFromSource is load for a product that supplies the certificate itself.
func loadFromSource(opts CAOptions) (httpserver.Location, certData, error) {
	path, pemBytes, err := opts.Source()
	if err != nil {
		return httpserver.Location{}, certData{}, locateError(opts, err)
	}
	loc := httpserver.Location{Dir: filepath.Dir(path), CertPath: path, Found: true}
	cd, err := parseCert(pemBytes)
	if err != nil {
		return loc, certData{}, unusableCert(path, err)
	}
	return loc, cd, nil
}

func unusableCert(path string, err error) error {
	return &Error{
		What: fmt.Sprintf("cannot use %s as a certificate", path),
		Why:  err.Error(),
		Next: "pass --cert with a file that holds exactly one PEM-encoded certificate (the server.crt the service generated)",
		Err:  err,
	}
}

func locateError(opts CAOptions, err error) error {
	var untrusted *httpserver.UntrustedError
	if errors.As(err, &untrusted) {
		return &Error{
			What: fmt.Sprintf("refusing to trust %s", untrusted.Path),
			Why: "install-ca makes this file a trusted root CA, and its directory is not private to root or you: " +
				untrusted.Err.Error(),
			Next: fmt.Sprintf("make %s and its parents owned by root and not writable by group or others, "+
				"or inspect the file yourself and pass it with --cert", filepath.Dir(untrusted.Path)),
			Err: err,
		}
	}
	var notFound *httpserver.NotFoundError
	if !errors.As(err, &notFound) {
		return &Error{
			What: "cannot look for the certificate",
			Why:  err.Error(),
			Next: "fix the permissions on that path, or pass --cert with the file's path",
			Err:  err,
		}
	}
	var tried strings.Builder
	if len(notFound.Tried) == 0 {
		tried.WriteString("\n  (no installed location is configured for this product)")
	}
	for _, p := range notFound.Tried {
		tried.WriteString("\n  " + p)
	}
	return &Error{
		What: "no certificate found; looked at:" + tried.String(),
		Why:  fmt.Sprintf("%s has not generated one in any of those places (the working directory is never searched)", opts.Product),
		Next: fmt.Sprintf("start %s once so it generates its certificate, or pass --cert with the file's path "+
			"(sudo drops environment variables, so a certificate directory exported in your shell is not seen)", opts.StartHint),
		Err: err,
	}
}

func failure(opts CAOptions, what string, err error) error {
	if errors.Is(err, ErrUnsupportedPlatform) {
		return &Error{
			What: what,
			Why:  fmt.Sprintf("%s has no trust-store support for %s", opts.Product, runtime.GOOS),
			Next: "import the certificate into your system's trust store by hand",
			Err:  err,
		}
	}
	e := &Error{What: what, Why: err.Error(), Err: err}
	if needsElevation(runtime.GOOS, os.Geteuid(), err) {
		e.Next = elevationHint(runtime.GOOS, opts.Product)
	} else {
		e.Next = "fix the cause above and run the command again"
	}
	return e
}

// needsElevation reports whether err is probably a missing-privilege failure:
// a permission error, any failure of a non-root Unix process (the trust-store
// utilities report privilege problems in free text), or certutil's "denied".
func needsElevation(goos string, euid int, err error) bool {
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	if goos == "windows" {
		msg := strings.ToLower(err.Error())
		return strings.Contains(msg, "denied") || strings.Contains(msg, "0x5")
	}
	return euid > 0
}

func elevationHint(goos, product string) string {
	if goos == "windows" {
		return fmt.Sprintf("run `%s install-ca` again from an elevated prompt (Run as administrator)", product)
	}
	return fmt.Sprintf("run it with sudo: `sudo %s install-ca`", product)
}

func describe(w io.Writer, cert *x509.Certificate, res Result) {
	write(w, "  Subject:     %s\n", subject(cert))
	if sans := sans(cert); len(sans) > 0 {
		write(w, "  SANs:        %s\n", strings.Join(sans, ", "))
	}
	write(w, "  SHA-256:     %s\n", Fingerprint(cert))
	for _, s := range res.Stores {
		write(w, "  Trust store: %s\n", s)
	}
	for _, s := range res.Skipped {
		write(w, "  Skipped:     %s\n", s)
	}
}

func subject(cert *x509.Certificate) string {
	if cert.Subject.CommonName != "" {
		return cert.Subject.CommonName
	}
	return cert.Subject.String()
}

func sans(cert *x509.Certificate) []string {
	out := append([]string(nil), cert.DNSNames...)
	for _, ip := range cert.IPAddresses {
		out = append(out, ip.String())
	}
	return out
}

// write sends summary text to w. A failed write to the operator's terminal
// leaves nothing useful to do, so it is deliberately not an error.
func write(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
