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
	"slices"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// installTimeout bounds the platform utilities (`security`,
// `update-ca-certificates`, `certutil`), so one that hangs does not hang the
// command. It is generous because running out kills the utility while it
// rewrites the system's bundle: Fedora's needs over a minute on a busy machine.
const installTimeout = 5 * time.Minute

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
	// certificate yet; an *Error is reported as it is.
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

	// Record, when its Dir is set, keeps the certificate install-ca trusted, so
	// that a later InstallCA or UninstallCA ends that trust although the daemon
	// serves another certificate by then. Others of the product's name are
	// reported and stay: they may be the product's on another computer.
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
// subject, the names it vouches for, SHA-256 fingerprint, the trust store, and the command that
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
				"an authority limited to its own names, and this is not it: " + err.Error(),
			Next: fmt.Sprintf("restart %s so it replaces the certificate (roots v0.29.2 or later), then run install-ca again", opts.StartHint),
			Err:  err,
		}
	}

	previous, err := recordedBefore(w, opts, cd)
	if err != nil {
		return err
	}
	if len(previous) == 0 {
		if err = opts.Record.Write(cd.pem); err != nil {
			return failure(opts, "recording the certificate to trust failed", err)
		}
	}
	timed, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	res, err := b.install(timed, opts.Product, cd)
	if err != nil {
		return failure(opts, "trusting the certificate failed", err)
	}

	write(w, "Trusted %s\n", loc.CertPath)
	describe(w, cert, res)
	write(w, "\nVerify the running service serves this certificate (the fingerprints must match):\n")
	write(w, "  curl -sk https://localhost:%d/__version | jq -r .tlsFingerprint\n", opts.Port)
	return replacePrevious(ctx, w, opts, b, cd, previous)
}

// recordedBefore is the certificate an earlier install-ca recorded, or nothing
// when there is none or it is cd. A record that is not the product's certificate
// is reported and replaced; a product without its own common name has nothing
// else to tell what was trusted, so there it stops the install.
func recordedBefore(w io.Writer, opts CAOptions, cd certData) ([]certData, error) {
	if err := checkRecordAccess(opts); err != nil {
		return nil, err
	}
	recorded, found, err := readRecord(opts)
	if err != nil {
		if opts.Cert.CommonName == "" {
			return nil, err
		}
		write(w, "Ignoring the trust record: %s\n", withoutNext(err))
	}
	if !found || recorded.cert.Equal(cd.cert) {
		return nil, nil
	}
	return []certData{recorded}, nil
}

// replacePrevious ends the trust in previous, now that cd is trusted. In this
// order previous is never the last trusted certificate, for whose removal macOS
// asks a password.
//
// The record names previous until it is gone, so the next run or an uninstall
// tries again; cd is found by the certificate the service serves. A trust that
// does not end is reported, not returned: the current certificate is trusted.
func replacePrevious(ctx context.Context, w io.Writer, opts CAOptions, b backend, cd certData, previous []certData) error {
	store, err := listTrusted(ctx, opts, b)
	if err == nil {
		_, err = untrust(ctx, w, opts, b, store, previous)
	}
	if err != nil {
		write(w, "\nWarning: %s\n", withoutNext(err))
		for _, old := range previous {
			write(w, "The current certificate is trusted, and so may be the one before it. Run install-ca again to remove that one. %s\n",
				removeByHand(runtime.GOOS, opts, old.cert))
		}
		return nil
	}
	if len(previous) > 0 {
		if err = opts.Record.Write(cd.pem); err != nil {
			return failure(opts, "recording the trusted certificate failed", err)
		}
	}
	reportOthers(w, opts, store, append(previous, cd))
	return nil
}

// newCertificate deletes the certificate the service generated, which makes it
// generate another when it next starts ([httpserver.EnsureCertificate]), and
// ends this host's trust in its authority. It deletes nothing an operator
// supplied. The key can stay: it is replaced with the certificate, and on
// Windows an administrator may not open it.
//
// The certificate goes first, so an old authority that cannot be removed never
// keeps a key that may have been copied in service.
func newCertificate(ctx context.Context, w io.Writer, opts CAOptions, b backend, goos string) error {
	loc, cd, err := loadGenerated(opts)
	if err != nil {
		return err
	}
	if err = checkRecordAccess(opts); err != nil {
		return err
	}
	dir, err := os.OpenRoot(loc.Dir)
	if err == nil {
		err = errors.Join(dir.Remove(filepath.Base(loc.CertPath)), dir.Close())
	}
	if err != nil {
		return failure(opts, "deleting the certificate failed", err)
	}
	write(w, "Deleted %s (SHA-256 %s)\n", loc.CertPath, Fingerprint(cd.cert))

	announcePasswordWindow(w, goos)
	old, store, err := untrustReplaced(ctx, w, opts, b, cd)
	if err != nil {
		var byHand strings.Builder
		for _, cert := range old {
			byHand.WriteString(" " + removeByHand(goos, opts, cert.cert))
		}
		return &Error{
			What: "the certificate is deleted, but this computer may still trust the authority that signed it",
			Why:  withoutNext(err),
			Next: fmt.Sprintf("restart %s, which makes a new certificate, and run install-ca to trust that one.%s", opts.Product, byHand.String()),
			Err:  err,
		}
	}
	write(w, "Next: restart %s, which makes a new certificate, then trust the new one again on every computer that trusted this one: "+
		"download it from Trust this certificate, or run install-ca on this host.\n", opts.Product)
	write(w, "Other computers trust the old one until you remove it there. So does a browser or an account "+
		"on this computer that you imported it into.\n")
	reportOthers(w, opts, store, old)
	return nil
}

// loadGenerated is load for a certificate about to be deleted: it refuses one
// the product did not generate.
func loadGenerated(opts CAOptions) (httpserver.Location, certData, error) {
	loc, cd, err := load(opts)
	if err != nil {
		return loc, cd, err
	}
	if err = httpserver.CheckSelfSignedShape(cd.cert, opts.Cert.CommonName); err != nil {
		return loc, cd, &Error{
			What: "leaving " + loc.CertPath + " as it is",
			Why:  opts.Product + " did not generate it: " + err.Error(),
			Next: "replace it where you got it, and copy the new certificate and key over the old ones",
			Err:  err,
		}
	}
	return loc, cd, nil
}

// untrustReplaced ends this host's trust in the authority of cd, the deleted
// certificate, and in the one install-ca recorded. It returns those two, and
// what the trust store held.
func untrustReplaced(ctx context.Context, w io.Writer, opts CAOptions, b backend, cd certData) (old, store []certData, err error) {
	recorded, found, err := readRecord(opts)
	if err != nil {
		write(w, "Ignoring the trust record: %s\n", withoutNext(err))
	}
	if found && !recorded.cert.Equal(cd.cert) {
		old = append(old, recorded)
	}
	old = append(old, cd)
	if store, err = listTrusted(ctx, opts, b); err != nil {
		return old, nil, err
	}
	removed, err := untrust(ctx, w, opts, b, store, old)
	if err != nil {
		return old, store, err
	}
	if removed == 0 {
		write(w, "This computer's trust store did not hold its authority.\n")
	}
	if found || removed > 0 {
		if err = opts.Record.Remove(); err != nil {
			return old, store, failure(opts, "removing the trust record failed", err)
		}
	}
	return old, store, nil
}

// certName is the common name of the product's certificates.
func (opts CAOptions) certName() string {
	if opts.Cert.CommonName == "" {
		return "localhost"
	}
	return opts.Cert.CommonName
}

// listTrusted lists the certificates of the product's name this host trusts.
func listTrusted(ctx context.Context, opts CAOptions, b backend) ([]certData, error) {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	found, err := b.trusted(ctx, opts.Product, opts.certName())
	if errors.Is(err, ErrUnsupportedPlatform) {
		return nil, nil
	}
	if err != nil {
		return nil, failure(opts, "listing the trusted "+opts.Product+" certificates failed", err)
	}
	return found, nil
}

// holds reports whether store holds exactly cd.
func holds(store []certData, cd certData) bool {
	return slices.ContainsFunc(store, func(have certData) bool { return have.cert.Equal(cd.cert) })
}

// untrust ends this host's trust in each of old that store, what the host
// trusts, holds. It returns how many it removed.
//
// The record names each one while its removal runs, and goes on naming the first
// that stays, so a run that fails or is cut off can be finished by the next. The
// recorded one therefore comes first in old. One that stays does not keep the
// others: a package that is being removed gets no second try.
func untrust(ctx context.Context, w io.Writer, opts CAOptions, b backend, store, old []certData) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	removed := 0
	var failed error
	for _, cd := range old {
		if !holds(store, cd) {
			continue
		}
		if failed == nil {
			failed = opts.Record.Write(cd.pem)
		}
		res, err := b.uninstall(ctx, opts.Product, cd)
		if err == nil && len(res.Stores) == 0 {
			err = errors.New(strings.Join(res.Skipped, "; "))
		}
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		removed++
		write(w, "Removed the previously trusted certificate (SHA-256 %s)\n", Fingerprint(cd.cert))
	}
	if failed != nil {
		return removed, failure(opts, "removing a previously trusted certificate failed", failed)
	}
	return removed, nil
}

// reportOthers names each certificate in store that the product made, but not
// here as far as anyone recorded: ours are the ones that were. A product without
// its own common name shares "localhost" with other tools and reports none.
func reportOthers(w io.Writer, opts CAOptions, store, ours []certData) {
	for _, cd := range store {
		if opts.Cert.CommonName == "" || holds(ours, cd) || !generatedBy(cd.cert, opts.Cert.CommonName) {
			continue
		}
		write(w, "Still trusted: SHA-256 %s; it may belong to %s on another computer or in another account. %s\n",
			Fingerprint(cd.cert), opts.Product, removeByHand(runtime.GOOS, opts, cd.cert))
	}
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
	timed, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	res, err := b.uninstall(timed, opts.Product, cd)
	if err != nil {
		return failure(opts, "removing the certificate from the trust store failed", err)
	}
	write(w, "Removed %s from the trust store\n", loc.CertPath)
	describe(w, cert, res)
	store, err := listTrusted(ctx, opts, b)
	if err != nil {
		write(w, "Warning: %s\n", withoutNext(err))
	}
	reportOthers(w, opts, store, []certData{cd})
	return nil
}

// uninstallRecorded ends the trust in the certificate install-ca recorded and in
// the one the service serves, which an install that did not finish trusted
// without a record.
func uninstallRecorded(ctx context.Context, w io.Writer, opts CAOptions, b backend) error {
	if err := checkName(opts.Product); err != nil {
		return err
	}
	if err := checkRecordAccess(opts); err != nil {
		return err
	}
	var old []certData
	recorded, found, err := readRecord(opts)
	switch {
	case err != nil && opts.Cert.CommonName == "":
		return err
	case err != nil:
		write(w, "Ignoring the trust record: %s\n", withoutNext(err))
	case found:
		old = append(old, recorded)
	}
	var missing *httpserver.NotFoundError
	switch _, served, err := loadGenerated(opts); {
	case err == nil && (!found || !served.cert.Equal(recorded.cert)):
		old = append(old, served)
	case errors.Is(err, fs.ErrPermission):
		return failure(opts, "reading the certificate failed", err)
	case err != nil && !errors.As(err, &missing):
		write(w, "Leaving the served certificate out: %s\n", withoutNext(err))
	}

	store, err := listTrusted(ctx, opts, b)
	if err != nil {
		return err
	}
	removed, err := untrust(ctx, w, opts, b, store, old)
	if err != nil {
		return err
	}
	if err = opts.Record.Remove(); err != nil {
		return failure(opts, "removing the trust record failed", err)
	}
	if removed == 0 {
		write(w, "Nothing to remove: this host does not trust its own %s certificate\n", opts.Product)
	}
	reportOthers(w, opts, store, old)
	return nil
}

// checkRecordAccess stops a run without the privilege to read the record
// before it tries, and fails, to change the trust store.
func checkRecordAccess(opts CAOptions) error {
	if _, _, err := readRecord(opts); errors.Is(err, fs.ErrPermission) {
		return failure(opts, "reading the trust record failed", err)
	}
	return nil
}

// withoutNext is err's text without its next step, for a message that gives
// its own.
func withoutNext(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.What + ": " + e.Why
	}
	return err.Error()
}

// removeByHand is how to remove cert, a certificate of the product's name that
// install-ca leaves or could not remove. The name alone would remove the current
// certificate with it, so each names what tells them apart in that place.
func removeByHand(goos string, opts CAOptions, cert *x509.Certificate) string {
	switch goos {
	case "darwin":
		return fmt.Sprintf("To remove it by hand, open Keychain Access, choose the System keychain, and delete the %q certificate "+
			"with the SHA-256 fingerprint %s.", opts.certName(), Fingerprint(cert))
	case "windows":
		return fmt.Sprintf("To remove it by hand, open certlm.msc, go to Trusted Root Certification Authorities > Certificates, "+
			"and delete the %q certificate with the serial number %x.", opts.certName(), cert.SerialNumber)
	default:
		return fmt.Sprintf("To remove it by hand, delete the file with the %q certificate of that fingerprint (%s) from your distribution's "+
			"trust anchors directory and rebuild the bundle (update-ca-certificates or update-ca-trust).", opts.certName(), Fingerprint(cert))
	}
}

// generatedBy reports whether cert is self-signed under commonName: the
// subject and issuer are that name and its signature verifies with its own
// key. Any shape an earlier release generated passes; that is enough to report
// one, never to trust it.
func generatedBy(cert *x509.Certificate, commonName string) bool {
	return cert.Subject.CommonName == commonName &&
		bytes.Equal(cert.RawIssuer, cert.RawSubject) &&
		cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) == nil
}

// readRecord reads the record, accepting only a certificate of the product's
// shape and common name. Host names are not compared: the record may predate
// a rename, and it must still be removable.
func readRecord(opts CAOptions) (certData, bool, error) {
	accept := func(c *x509.Certificate) error { return httpserver.CheckSelfSignedShape(c, opts.certName()) }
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
	cd, err := located(loc)
	if err != nil {
		return loc, certData{}, unusableCert(loc.CertPath, err)
	}
	return loc, cd, nil
}

// located is the certificate at loc: the bytes the Locator judged, or the file
// the operator named. A judged path is never read again, since the service
// account can replace what is there.
func located(loc httpserver.Location) (certData, error) {
	if loc.Cert != nil {
		return parseCert(loc.Cert)
	}
	return loadCert(loc.CertPath)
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
		Next: "pass --cert with the server.crt the service generated, or a file that holds exactly one PEM-encoded certificate",
		Err:  err,
	}
}

func locateError(opts CAOptions, err error) error {
	// A Source that already says what, why and next is reported as it is.
	var complete *Error
	if errors.As(err, &complete) {
		return err
	}
	var untrusted *httpserver.UntrustedError
	if errors.As(err, &untrusted) {
		owner := "root"
		if account := opts.Locator.ServiceAccount; account != "" {
			owner = "root or the " + account + " service account"
		}
		return &Error{
			What: fmt.Sprintf("refusing to trust %s", untrusted.Path),
			Why: "install-ca makes this file a trusted root CA, and its directory is not private to " + owner + ": " +
				untrusted.Err.Error(),
			Next: fmt.Sprintf("make %s and its parents owned by %s and not writable by group or others, "+
				"or inspect the file yourself and pass it with --cert", filepath.Dir(untrusted.Path), owner),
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
		e.Next = elevationHint(runtime.GOOS)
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

// elevationHint names no whole command, since install-ca has more than one action.
func elevationHint(goos string) string {
	if goos == "windows" {
		return "run the same command again from an elevated prompt (Run as administrator)"
	}
	return "run the same command again with sudo"
}

func describe(w io.Writer, cert *x509.Certificate, res Result) {
	write(w, "  Subject:     %s\n", subject(cert))
	if vouched := vouchesFor(cert); len(vouched) > 0 {
		write(w, "  Vouches for: %s\n", strings.Join(vouched, ", "))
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

// vouchesFor is every name and address the name constraints of cert permit.
func vouchesFor(cert *x509.Certificate) []string {
	out := slices.Clone(cert.PermittedDNSDomains)
	for _, r := range cert.PermittedIPRanges {
		out = append(out, r.IP.String())
	}
	return out
}

// write sends summary text to w. A failed write to the operator's terminal
// leaves nothing useful to do, so it is deliberately not an error.
func write(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
