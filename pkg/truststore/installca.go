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

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// installTimeout bounds the platform utilities (`security`,
// `update-ca-certificates`), so one that hangs does not hang the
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

	// Record, when its Dir is set, keeps the certificates install-ca trusted, so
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
	// name is commonName, and the files it could read no certificate from.
	trusted func(ctx context.Context, name, commonName string) (found []certData, skipped []string, err error)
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
			Next: fmt.Sprintf("restart %s so it replaces the certificate, then run install-ca again", opts.StartHint),
			Err:  err,
		}
	}

	recorded, refused, err := recordedBefore(ctx, w, opts, b)
	if err != nil {
		return err
	}
	if len(recorded) >= maxRecorded && !holds(recorded, cd) {
		return &Error{
			What: "refusing to trust another certificate",
			Why: fmt.Sprintf("%s already names %d certificates that were trusted here and could not be removed",
				opts.Record.Dir, len(recorded)),
			Next: "run install-ca --uninstall to remove them, then run install-ca again",
		}
	}
	if err = writeRecord(opts, withCert(recorded, cd)); err != nil {
		return failure(opts, "recording the certificate to trust failed", err)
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
	replacePrevious(ctx, w, opts, b, cd, withoutCert(recorded, cd), refused)
	return nil
}

// recordedBefore is what install-ca trusted here before, and what the record names
// that is not the product's own. A record it cannot use is reported and replaced; a
// product without its own common name has nothing else to tell what was trusted, so
// there it is an error.
func recordedBefore(ctx context.Context, w io.Writer, opts CAOptions, b backend) (recorded, refused []certData, err error) {
	if err = checkRecordAccess(opts); err != nil {
		return nil, nil, err
	}
	recorded, refused, err = readRecord(opts)
	if err != nil && opts.Cert.CommonName == "" {
		return nil, nil, err
	}
	reportRecord(ctx, w, opts, b, refused, err)
	return recorded, refused, nil
}

// reportRecord says what a run leaves out of the record: all of it, if reading it
// failed with err, or each certificate in refused, which it takes off the list.
func reportRecord(ctx context.Context, w io.Writer, opts CAOptions, b backend, refused []certData, err error) {
	if err != nil {
		write(w, "Ignoring the trust record: %s\n", withoutNext(err))
	}
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	for _, cd := range refused {
		write(w, "Taking a certificate off the trust record that is not %s's own: SHA-256 %s.", opts.Product, Fingerprint(cd.cert))
		// Its name may not be the product's, so listTrusted would miss it.
		store, _, err := b.trusted(ctx, opts.Product, cd.cert.Subject.CommonName)
		switch {
		case err != nil:
			write(w, " Could not check whether this computer trusts it.")
		case holds(store, cd):
			write(w, " It stays trusted. %s", removeByHand(runtime.GOOS, cd.cert))
		}
		write(w, "\n")
	}
}

// replacePrevious ends the trust in previous, now that cd is trusted. In this
// order previous is never the last trusted certificate, for whose removal macOS
// asks a password. A trust that does not end is reported, not returned: the
// current certificate is trusted, and the record leaves the rest to the next run.
func replacePrevious(ctx context.Context, w io.Writer, opts CAOptions, b backend, cd certData, previous, refused []certData) {
	store, err := listTrusted(ctx, w, opts, b)
	stay := previous
	if err == nil {
		stay, err = untrust(ctx, w, opts, b, store, previous, cd)
	}
	if err != nil {
		write(w, "\nWarning: %s\n", withoutNext(err))
		for _, old := range stay {
			write(w, "The current certificate is trusted, and so may be an earlier one. Run install-ca again to remove that one. %s\n",
				removeByHand(runtime.GOOS, old.cert))
		}
		return
	}
	reportOthers(w, opts, store, slices.Concat(previous, refused, []certData{cd}))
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
	recorded, refused, err := readRecord(opts)
	reportRecord(ctx, w, opts, b, refused, err)
	store, listErr := listTrusted(ctx, w, opts, b)
	unsupported := errors.Is(listErr, ErrUnsupportedPlatform)
	old := recorded
	if holds(store, cd) || (listErr != nil && !unsupported) {
		// Once the file is gone, only the record can tell a later run which
		// authority to remove.
		old = withCert(recorded, cd)
	}
	if len(old) > len(recorded) || len(refused) > 0 {
		if err = writeRecord(opts, old); err != nil {
			return failure(opts, "recording the certificate to delete failed", err)
		}
	}
	dir, err := opendir.Folder(loc.Dir)
	if err == nil {
		err = errors.Join(dir.Remove(filepath.Base(loc.CertPath)), dir.Close())
	}
	if err != nil {
		return failure(opts, "deleting the certificate failed", err)
	}
	write(w, "Deleted %s (SHA-256 %s)\n", loc.CertPath, Fingerprint(cd.cert))

	announcePasswordWindow(w, goos)
	held := slices.ContainsFunc(old, func(cd certData) bool { return holds(store, cd) })
	stay, err := old, listErr
	if err == nil {
		stay, err = untrust(ctx, w, opts, b, store, old)
	}
	if err != nil && !unsupported {
		var byHand strings.Builder
		for _, cd := range stay {
			byHand.WriteString(" " + removeByHand(goos, cd.cert))
		}
		return &Error{
			What: "the certificate is deleted, but this computer may still trust the authority that signed it",
			Why:  withoutNext(err),
			Next: fmt.Sprintf("restart %s, which makes a new certificate, and run install-ca to trust that one.%s", opts.Product, byHand.String()),
			Err:  err,
		}
	}
	switch {
	case unsupported:
		write(w, "Could not check whether this computer trusts it.\n")
	case !held:
		write(w, "This computer's trust store did not hold its authority.\n")
	}
	write(w, "Next: restart %s, which makes a new certificate, then trust the new one again on every computer that trusted this one: "+
		"download it from Trust this certificate, or run install-ca on this host.\n", opts.Product)
	write(w, "Other computers trust the old one until you remove it there. So does a browser or an account "+
		"on this computer that you imported it into.\n")
	reportOthers(w, opts, store, slices.Concat(old, refused))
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

// certName is the common name of the product's certificates.
func (opts CAOptions) certName() string {
	if opts.Cert.CommonName == "" {
		return "localhost"
	}
	return opts.Cert.CommonName
}

// listTrusted lists the certificates of the product's name this host trusts.
func listTrusted(ctx context.Context, w io.Writer, opts CAOptions, b backend) ([]certData, error) {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	found, skipped, err := b.trusted(ctx, opts.Product, opts.certName())
	if err != nil {
		return nil, failure(opts, "listing the trusted "+opts.Product+" certificates failed", err)
	}
	if len(skipped) > 0 {
		write(w, "Skipped, because no certificate could be read from it: %s\n", strings.Join(skipped, ", "))
	}
	return found, nil
}

// holds reports whether store holds exactly cd.
func holds(store []certData, cd certData) bool {
	return slices.ContainsFunc(store, func(have certData) bool { return have.cert.Equal(cd.cert) })
}

// withCert is list and cd, once.
func withCert(list []certData, cd certData) []certData {
	return append(withoutCert(list, cd), cd)
}

// withoutCert is list without cd. It leaves list as it is.
func withoutCert(list []certData, cd certData) []certData {
	return slices.DeleteFunc(slices.Clone(list), func(have certData) bool { return have.cert.Equal(cd.cert) })
}

// untrust ends this host's trust in each of old that store, what the host
// trusts, holds. The record names all of old, and current, before any is removed,
// and each of old is taken off once it is gone, so the next run finishes one that
// fails or is cut off. One that stays does not keep the others: a package that is
// being removed gets no second try. It returns those that stay.
func untrust(ctx context.Context, w io.Writer, opts CAOptions, b backend, store, old []certData, current ...certData) ([]certData, error) {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	if len(old) == 0 {
		return nil, nil
	}
	if err := writeRecord(opts, slices.Concat(old, current)); err != nil {
		return old, failure(opts, "recording the certificates to remove failed", err)
	}
	stay := old
	var failed error
	for _, cd := range old {
		if holds(store, cd) {
			res, err := b.uninstall(ctx, opts.Product, cd)
			if err == nil && len(res.Stores) == 0 && res.Elsewhere == "" {
				err = errors.New(strings.Join(res.Skipped, "; "))
			}
			if err != nil {
				failed = errors.Join(failed, err)
				continue
			}
			if len(res.Stores) > 0 {
				write(w, "Removed the previously trusted certificate (SHA-256 %s)\n", Fingerprint(cd.cert))
			}
			reportElsewhere(w, cd, res)
		}
		stay = withoutCert(stay, cd)
		if err := writeRecord(opts, slices.Concat(stay, current)); err != nil {
			return stay, failure(opts, "updating the trust record failed", errors.Join(failed, err))
		}
	}
	if failed != nil {
		return stay, failure(opts, "removing a previously trusted certificate failed", failed)
	}
	return stay, nil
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
			Fingerprint(cd.cert), opts.Product, removeByHand(runtime.GOOS, cd.cert))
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
	if len(res.Stores) > 0 {
		write(w, "Removed %s from the trust store\n", loc.CertPath)
	} else {
		write(w, "%s was not in this computer's own trust store\n", loc.CertPath)
	}
	describe(w, cert, res)
	reportElsewhere(w, cd, res)
	store, err := listTrusted(ctx, w, opts, b)
	if err != nil {
		write(w, "Warning: %s\n", withoutNext(err))
	}
	reportOthers(w, opts, store, []certData{cd})
	return nil
}

// uninstallRecorded ends the trust in the certificates install-ca recorded and in
// the one the service serves, which a record that is lost or refused does not name.
// A served one that may not be read is an error only once the recorded ones are
// gone: a package that is being removed gets no second try.
func uninstallRecorded(ctx context.Context, w io.Writer, opts CAOptions, b backend) error {
	if err := checkName(opts.Product); err != nil {
		return err
	}
	recorded, refused, err := recordedBefore(ctx, w, opts, b)
	if err != nil {
		return err
	}
	store, err := listTrusted(ctx, w, opts, b)
	if err != nil {
		return err
	}
	old := recorded
	var missing *httpserver.NotFoundError
	var unread error
	switch _, served, err := loadGenerated(opts); {
	case err == nil && holds(store, served):
		old = withCert(recorded, served)
	case errors.Is(err, fs.ErrPermission):
		unread = failure(opts, "reading the certificate failed", err)
	case err != nil && !errors.As(err, &missing):
		write(w, "Leaving the served certificate out: %s\n", withoutNext(err))
	}
	held := slices.ContainsFunc(old, func(cd certData) bool { return holds(store, cd) })
	if _, err = untrust(ctx, w, opts, b, store, old); err != nil {
		return err
	}
	reportOthers(w, opts, store, slices.Concat(old, refused))
	if err = opts.Record.Remove(); err != nil {
		return errors.Join(unread, failure(opts, "removing the trust record failed", err))
	}
	if !held && unread == nil {
		write(w, "Nothing to remove: this host does not trust its own %s certificate\n", opts.Product)
	}
	return unread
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

// removeByHand is how to remove cert, which install-ca leaves or could not
// remove. The name alone would remove the current certificate with it, so each
// names what tells them apart in that place.
func removeByHand(goos string, cert *x509.Certificate) string {
	switch goos {
	case "darwin":
		return fmt.Sprintf("To remove it by hand, open Keychain Access, choose the System keychain, and delete the %q certificate "+
			"with the SHA-256 fingerprint %s.", cert.Subject.CommonName, Fingerprint(cert))
	case "windows":
		return fmt.Sprintf("To remove it by hand, open certlm.msc, go to Trusted Root Certification Authorities > Certificates, "+
			"and delete the %q certificate with the serial number %x.", cert.Subject.CommonName, cert.SerialNumber.Bytes())
	default:
		return fmt.Sprintf("To remove it by hand, delete the file with the %q certificate of that fingerprint (%s) from your distribution's "+
			"trust anchors directory and rebuild the bundle (update-ca-certificates or update-ca-trust).", cert.Subject.CommonName, Fingerprint(cert))
	}
}

// generatedBy reports whether cert is self-signed under commonName: the
// subject and issuer are that name and its signature verifies with its own
// key. That is enough to report one, never to trust it.
func generatedBy(cert *x509.Certificate, commonName string) bool {
	return cert.Subject.CommonName == commonName &&
		bytes.Equal(cert.RawIssuer, cert.RawSubject) &&
		cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) == nil
}

// readRecord reads the record, accepting only certificates of the product's
// shape and common name, and returns the others apart. Host names are not
// compared: the record may predate a rename, and it must still be removable. For a
// product without its own common name one refused certificate spoils the record.
func readRecord(opts CAOptions) (recorded, refused []certData, err error) {
	var why error
	accept := func(c *x509.Certificate) error {
		err := httpserver.CheckSelfSignedShape(c, opts.certName())
		why = errors.Join(why, err)
		return err
	}
	own, others, err := opts.Record.Read(accept)
	if err == nil && len(others) > 0 && opts.Cert.CommonName == "" {
		err = fmt.Errorf("%w: %w", ErrRecordRefused, why)
	}
	if err != nil {
		return nil, nil, &Error{
			What: "refusing to use the trust record in " + opts.Record.Dir,
			Why:  err.Error(),
			Next: fmt.Sprintf("inspect %s; remove it only if you know which certificates it names, "+
				"and remove those from the trust store yourself", opts.Record.Dir),
			Err: err,
		}
	}
	return certDataOf(own), certDataOf(others), nil
}

func certDataOf(certs []*x509.Certificate) []certData {
	list := make([]certData, 0, len(certs))
	for _, cert := range certs {
		list = append(list, certData{cert: cert, pem: PEM(cert)})
	}
	return list
}

// writeRecord records list, or removes the record when list is empty.
func writeRecord(opts CAOptions, list []certData) error {
	if len(list) == 0 {
		return opts.Record.Remove()
	}
	certs := make([]*x509.Certificate, 0, len(list))
	for _, cd := range list {
		certs = append(certs, cd.cert)
	}
	return opts.Record.Write(certs)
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

// privateTo names, in goos's own words, who may own the certificate's directory
// and who must not be able to write to it.
func privateTo(goos, serviceAccount string) (string, string) {
	switch {
	case goos == "windows":
		return "Administrators or SYSTEM", "Users or any other account"
	case serviceAccount != "":
		return "root or the " + serviceAccount + " service account", "group or others"
	default:
		return "root", "group or others"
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
		owner, others := privateTo(runtime.GOOS, opts.Locator.ServiceAccount)
		return &Error{
			What: fmt.Sprintf("refusing to trust %s", untrusted.Path),
			Why: "install-ca makes this file a trusted root CA, and its directory is not private to " + owner + ": " +
				untrusted.Err.Error(),
			Next: fmt.Sprintf("make %s and its parents owned by %s and not writable by %s, "+
				"or inspect the file yourself and pass it with --cert", filepath.Dir(untrusted.Path), owner, others),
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
	if needsElevation(os.Geteuid(), err) {
		e.Next = elevationHint(runtime.GOOS)
	} else {
		e.Next = "fix the cause above and run the command again"
	}
	return e
}

// needsElevation reports whether err is probably a missing-privilege failure:
// a permission error, or any failure of a non-root Unix process, whose trust-store
// utilities report privilege problems in free text. Windows has no user id (-1).
func needsElevation(euid int, err error) bool {
	return errors.Is(err, fs.ErrPermission) || euid > 0
}

func reportElsewhere(w io.Writer, cd certData, res Result) {
	if res.Elsewhere != "" {
		write(w, "This computer still trusts the certificate with SHA-256 %s: %s.\n", Fingerprint(cd.cert), res.Elsewhere)
	}
}

// elevationHint names no whole command, since install-ca has more than one action.
func elevationHint(goos string) string {
	if goos == "windows" {
		return "run the same command again in PowerShell as administrator"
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
