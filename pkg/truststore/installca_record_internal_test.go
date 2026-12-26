// SPDX-License-Identifier: BUSL-1.1

// Windows trusts only SYSTEM and Administrators for a record, not the test
// runner's own account; see record_test.go.

//go:build !windows

package truststore

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

func recordedOpts(t *testing.T) (CAOptions, string) {
	t.Helper()
	certDir := t.TempDir()
	writeServerCert(t, certDir, fixedNow.Add(time.Hour))
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o := opts(certDir)
	o.Record = Record{Dir: filepath.Join(tmp, "trust")}
	return o, filepath.Join(certDir, "server.crt")
}

func record(t *testing.T, o CAOptions, pems ...[]byte) {
	t.Helper()
	var certs []*x509.Certificate
	for _, data := range pems {
		certs = append(certs, parsed(t, data)[0].cert)
	}
	if err := o.Record.Write(certs); err != nil {
		t.Fatal(err)
	}
}

// recordOf is what the record names, one PEM block after another.
func recordOf(t *testing.T, o CAOptions) []byte {
	t.Helper()
	certs, _, err := o.Record.Read(acceptAny)
	if err != nil {
		t.Fatal(err)
	}
	var list []byte
	for _, cert := range certs {
		list = append(list, PEM(cert)...)
	}
	return list
}

// authorityPEM is the certificate that install-ca takes from the file at path.
func authorityPEM(t *testing.T, path string) []byte {
	t.Helper()
	cd, err := loadCert(path)
	if err != nil {
		t.Fatal(err)
	}
	return cd.pem
}

// A certificate file replaced after install-ca validated it is never what
// gets trusted or recorded: both use the bytes read once, and the record is
// written before the trust store changes.
func TestInstallCARecordsTheBytesItTrusts(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	validated := authorityPEM(t, certPath)
	var trusted, recordedAtTrust []byte
	b := backend{
		install: func(_ context.Context, _ string, cd certData) (Result, error) {
			writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
			trusted = cd.pem
			recordedAtTrust = recordOf(t, o)
			return Result{}, nil
		},
		uninstall: func(context.Context, string, certData) (Result, error) {
			t.Fatal("nothing was recorded, so nothing should be untrusted")
			return Result{}, nil
		},
		trusted: func(context.Context, string, string) ([]certData, []string, error) { return nil, nil, nil },
	}
	if err := installCA(t.Context(), &bytes.Buffer{}, o, b, func() time.Time { return fixedNow }); err != nil {
		t.Fatal(err)
	}
	recorded := recordOf(t, o)
	if bytes.Equal(authorityPEM(t, certPath), validated) {
		t.Fatal("the test did not swap the certificate file")
	}
	for name, got := range map[string][]byte{"trusted": trusted, "recorded at trust": recordedAtTrust, "recorded": recorded} {
		if !bytes.Equal(got, validated) {
			t.Errorf("%s bytes are not the validated certificate", name)
		}
	}
}

func TestInstallCAReplacesTheRecordedRoot(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		previous      func(t *testing.T, o CAOptions, current []byte) []byte
		wantUntrusted bool
	}{
		"first install": {previous: func(*testing.T, CAOptions, []byte) []byte { return nil }},
		"same certificate again": {previous: func(_ *testing.T, _ CAOptions, current []byte) []byte {
			return current
		}},
		"a replaced certificate": {previous: func(t *testing.T, _ CAOptions, _ []byte) []byte {
			dir := t.TempDir()
			writeServerCert(t, dir, fixedNow.Add(time.Hour))
			return authorityPEM(t, filepath.Join(dir, "server.crt"))
		}, wantUntrusted: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			current := authorityPEM(t, certPath)
			prev := tt.previous(t, o, current)
			if prev != nil {
				record(t, o, prev)
			}
			fb := &fakeBackend{store: parsed(t, prev)}
			if err := installCA(t.Context(), &bytes.Buffer{}, o, fb.backend(), func() time.Time { return fixedNow }); err != nil {
				t.Fatal(err)
			}
			if got := len(fb.uninstalled) == 1; got != tt.wantUntrusted {
				t.Fatalf("untrusted %v, want one untrust: %v", fb.uninstalled, tt.wantUntrusted)
			}
			if tt.wantUntrusted && fb.uninstalled[0] != "seed "+fingerprintOf(t, prev) {
				t.Fatalf("untrusted %v, want the previously recorded root", fb.uninstalled)
			}
			if recorded := recordOf(t, o); !bytes.Equal(recorded, current) {
				t.Fatal("the record does not hold the newly trusted certificate")
			}
		})
	}
}

// A record that is not the product's certificate is reported and never acted
// on. A product without its own common name has nothing else to go by, so there
// it stops both directions.
func TestForeignRecordIsNeverActedOn(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		op      string
		noCN    bool
		wantErr error
	}{{op: "install"}, {op: "uninstall"},
		{op: "install", noCN: true, wantErr: ErrRecordRefused}, {op: "uninstall", noCN: true, wantErr: ErrRecordRefused}} {
		t.Run(fmt.Sprintf("%s noCN=%v", tt.op, tt.noCN), func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			if tt.noCN {
				o.Cert.CommonName = ""
				writeCertWith(t, filepath.Dir(certPath), o.Cert)
			}
			foreign := authorityPEM(t, makeForeignCert(t))
			record(t, o, foreign)
			old := unconstrainedCert(t, "The Seed Self-Signed", true)
			fb := &fakeBackend{store: append(parsed(t, foreign), old)}
			var out bytes.Buffer
			err := runOp(t, tt.op, o, fb.backend(), &out)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if len(fb.installed)+len(fb.uninstalled) != 0 {
					t.Fatalf("installs %v, uninstalls %v; want no change", fb.installed, fb.uninstalled)
				}
				return
			}
			if len(fb.uninstalled) != 0 {
				t.Fatalf("untrusted %v, want nothing", fb.uninstalled)
			}
			for _, want := range []string{"Taking a certificate off the trust record that is not seed's own: SHA-256 " + fingerprintOf(t, foreign), "It stays trusted. To remove it", "Still trusted: SHA-256 " + Fingerprint(old.cert)} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
			}
		})
	}
}

// An uninstall ends the trust in the recorded certificate and in the served one,
// which a lost record does not name.
func TestUninstallCARemovesWhatWasTrusted(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	fb := &fakeBackend{}
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend()); err != nil || len(fb.uninstalled) != 0 {
		t.Fatalf("uninstall with nothing trusted: %v, untrusted %v", err, fb.uninstalled)
	}

	recorded := authorityPEM(t, certPath)
	record(t, o, recorded)
	writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
	served := authorityPEM(t, certPath)
	fb.store = append(parsed(t, recorded), parsed(t, served)...)
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend()); err != nil {
		t.Fatal(err)
	}
	want := []string{"seed " + fingerprintOf(t, recorded), "seed " + fingerprintOf(t, served)}
	if !slices.Equal(fb.uninstalled, want) {
		t.Fatalf("untrusted %v, want %v", fb.uninstalled, want)
	}
	if recordOf(t, o) != nil {
		t.Fatal("the record survived uninstall")
	}
}

// The recorded certificates lose their trust whatever is wrong with the served
// one. An authority of the product's name that no record names is only reported.
func TestUninstallCAWithoutTheServedCertificate(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		served  error
		wantErr string
		wantOut string
	}{
		"unreadable": {
			served:  &fs.PathError{Op: "open", Path: "server.crt", Err: fs.ErrPermission},
			wantErr: "reading the certificate failed",
		},
		"folder refused": {
			served:  &httpserver.UntrustedError{Path: "server.crt", Err: errors.New("access is not restricted")},
			wantOut: "Leaving the served certificate out: ",
		},
		"none": {served: &httpserver.NotFoundError{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			var made [][]byte
			for range 4 {
				writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
				made = append(made, authorityPEM(t, certPath))
			}
			first, gone, second, other := made[0], made[1], made[2], made[3]
			record(t, o, first, gone, second)
			fb := &fakeBackend{store: slices.Concat(parsed(t, first), parsed(t, second), parsed(t, other))}
			o.Source = func() (string, []byte, error) { return "", nil, tt.served }

			var out bytes.Buffer
			err := uninstallCA(t.Context(), &out, o, fb.backend())
			if (err == nil) != (tt.wantErr == "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
			if want := []string{"seed " + fingerprintOf(t, first), "seed " + fingerprintOf(t, second)}; !slices.Equal(fb.uninstalled, want) {
				t.Errorf("untrusted %v, want %v", fb.uninstalled, want)
			}
			if recordOf(t, o) != nil {
				t.Error("the record survived uninstall")
			}
			if left := "Still trusted: SHA-256 " + fingerprintOf(t, other); !strings.Contains(out.String(), left) || !strings.Contains(out.String(), tt.wantOut) {
				t.Errorf("want %q and %q in:\n%s", left, tt.wantOut, out.String())
			}
		})
	}
}

// A record that others could have written decides nothing. What stays trusted is
// named, with how to remove it.
func TestUninstallCADoesNotFollowAWritableRecord(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	recorded := authorityPEM(t, certPath)
	record(t, o, recorded)
	dir, err := os.OpenRoot(o.Record.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(dir.Chmod(recordFileName, 0o666), dir.Close()); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(certPath); err != nil {
		t.Fatal(err)
	}
	fb := &fakeBackend{store: parsed(t, recorded)}
	var out bytes.Buffer
	if err = uninstallCA(t.Context(), &out, o, fb.backend()); !errors.Is(err, ErrRecordRefused) {
		t.Errorf("err = %v, want ErrRecordRefused", err)
	}
	if len(fb.uninstalled) != 0 {
		t.Errorf("untrusted %v, want nothing", fb.uninstalled)
	}
	for _, want := range []string{"Ignoring the trust record: ", "Still trusted: SHA-256 " + fingerprintOf(t, recorded), "To remove it by hand"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

// --new-certificate untrusts the authority it deletes and the recorded one,
// which an earlier certificate may have had. The same product on another computer
// has an authority of the same name, which stays. One that cannot be removed is an
// error, after the certificate is gone.
func TestNewCertificateEndsTheTrust(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		current, recorded bool // whether the store holds it
		backendErr        error
	}{
		"the current one":      {current: true},
		"the recorded one":     {recorded: true},
		"both":                 {current: true, recorded: true},
		"neither":              {},
		"it cannot be removed": {current: true, backendErr: errors.New("the store is locked")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			earlierDir := t.TempDir()
			writeServerCert(t, earlierDir, fixedNow.Add(time.Hour))
			earlier := authorityPEM(t, filepath.Join(earlierDir, "server.crt"))
			record(t, o, earlier)
			fb := &fakeBackend{store: []certData{unconstrainedCert(t, o.Cert.CommonName, true)}, err: tt.backendErr}
			var want []string
			current := authorityPEM(t, certPath)
			if tt.recorded {
				fb.store, want = append(fb.store, parsed(t, earlier)...), append(want, "seed "+fingerprintOf(t, earlier))
			}
			if tt.current {
				fb.store, want = append(fb.store, parsed(t, current)...), append(want, "seed "+fingerprintOf(t, current))
			}

			var out bytes.Buffer
			err := newCertificate(t.Context(), &out, o, fb.backend(), "linux")
			if _, statErr := os.Stat(certPath); !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("the certificate is still there: %v", statErr)
			}
			if !slices.Equal(fb.uninstalled, want) {
				t.Errorf("untrusted %q, want %q", fb.uninstalled, want)
			}
			var stays []byte
			if tt.backendErr != nil {
				stays = current
			}
			if !bytes.Equal(recordOf(t, o), stays) {
				t.Error("the record does not name exactly the authority that is still trusted")
			}
			if !errors.Is(err, tt.backendErr) {
				t.Fatalf("err = %v, want %v", err, tt.backendErr)
			}
			if tt.backendErr != nil {
				for _, part := range []string{"the certificate is deleted", "the store is locked", "restart seed", "To remove it"} {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("the error does not say %q:\n%v", part, err)
					}
				}
			}
		})
	}
}

// A certificate that a part of the trust store outside this computer's own holds
// too is said to be still trusted, and is not a failure: the record goes.
func TestUninstallCASaysWhatIsTrustedElsewhere(t *testing.T) {
	t.Parallel()
	for name, own := range map[string][]string{"beside its own": {"Fake store"}, "only there": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			trusted := authorityPEM(t, certPath)
			record(t, o, trusted)
			b := (&fakeBackend{store: parsed(t, trusted)}).backend()
			b.uninstall = func(context.Context, string, certData) (Result, error) {
				return Result{Stores: own, Elsewhere: "it comes from group policy"}, nil
			}
			var out bytes.Buffer
			if err := uninstallCA(t.Context(), &out, o, b); err != nil {
				t.Fatal(err)
			}
			want := "This computer still trusts the certificate with SHA-256 " + fingerprintOf(t, trusted) + ": it comes from group policy.\n"
			if strings.Count(out.String(), want) != 1 {
				t.Errorf("output lacks %q:\n%s", want, out.String())
			}
			if got := strings.Contains(out.String(), "Removed the previously trusted certificate"); got != (own != nil) {
				t.Errorf("says it removed one: %v\n%s", got, out.String())
			}
			if len(recordOf(t, o)) != 0 {
				t.Error("the record still names it")
			}
		})
	}
}

// A product without its own common name has only its record: uninstall removes
// that root and no other.
func TestUninstallCAWithoutACommonNameUsesTheRecord(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	o.Cert.CommonName = ""
	recorded := writeCertWith(t, filepath.Dir(certPath), o.Cert)
	record(t, o, recorded)
	fb := &fakeBackend{store: append(parsed(t, recorded), unconstrainedCert(t, "localhost", true))}
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fb.uninstalled, []string{"seed " + fingerprintOf(t, recorded)}) {
		t.Fatalf("untrusted %v, want only the recorded root", fb.uninstalled)
	}
}

// An old root that cannot be removed never stands in the way of trusting the
// certificate the service serves now, but it does stop an uninstall. The record
// goes on naming it, so the next run finishes.
func TestOldRootThatCannotBeRemoved(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"install", "uninstall"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			previous := authorityPEM(t, certPath)
			record(t, o, previous)
			writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
			current := authorityPEM(t, certPath)
			fb := &fakeBackend{store: append(parsed(t, previous), parsed(t, current)...)}
			b := fb.backend()
			b.uninstall = func(context.Context, string, certData) (Result, error) {
				return Result{}, errors.New("SecItemDelete failed")
			}
			var out bytes.Buffer
			err := runOp(t, op, o, b, &out)
			if recorded := recordOf(t, o); !bytes.Equal(recorded, slices.Concat(previous, current)) {
				t.Fatal("the record does not name both roots, which are still trusted")
			}
			if op == "uninstall" {
				if err == nil || !strings.Contains(err.Error(), "SecItemDelete failed") {
					t.Fatalf("err = %v, want the failed removal", err)
				}
				return
			}
			if err != nil || len(fb.installed) != 1 {
				t.Fatalf("err = %v, installs %v; want the current certificate trusted", err, fb.installed)
			}
			for _, want := range []string{"Warning: ", "SecItemDelete failed", "Run install-ca again", "To remove it", "Trusted "} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
			}
			if strings.Contains(out.String(), "Next:") {
				t.Errorf("the warning gives two next steps:\n%s", out.String())
			}

			if err = runOp(t, op, o, fb.backend(), &out); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(fb.uninstalled, []string{"seed " + fingerprintOf(t, previous)}) {
				t.Errorf("the second run untrusted %v, want the old root", fb.uninstalled)
			}
			if recorded := recordOf(t, o); !bytes.Equal(recorded, current) {
				t.Error("the record does not name the current certificate after the second run")
			}
		})
	}
}

// One that stays does not keep the other, and the record names the one that
// stays, whichever it is.
func TestUninstallCARecordsWhatStays(t *testing.T) {
	t.Parallel()
	for _, stays := range []string{"recorded", "served"} {
		t.Run(stays, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			certs := map[string][]byte{"recorded": authorityPEM(t, certPath)}
			record(t, o, certs["recorded"])
			writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
			certs["served"] = authorityPEM(t, certPath)
			fb := &fakeBackend{store: append(parsed(t, certs["recorded"]), parsed(t, certs["served"])...)}
			b := fb.backend()
			b.uninstall = func(ctx context.Context, name string, cd certData) (Result, error) {
				if Fingerprint(cd.cert) == fingerprintOf(t, certs[stays]) {
					return Result{}, errors.New("SecItemDelete failed")
				}
				return fb.backend().uninstall(ctx, name, cd)
			}
			if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, b); err == nil {
				t.Fatal("no error although one stays trusted")
			}
			if len(fb.uninstalled) != 1 {
				t.Errorf("untrusted %v, want the other one", fb.uninstalled)
			}
			if recorded := recordOf(t, o); !bytes.Equal(recorded, certs[stays]) {
				t.Error("the record does not name the one that stays")
			}
		})
	}
}

// Roots that could not be removed over several renewals are all remembered, and
// an uninstall that can remove them ends every trust.
func TestEveryRootThatStaysIsRemembered(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	fb := &fakeBackend{}
	stuck := fb.backend()
	stuck.uninstall = func(context.Context, string, certData) (Result, error) {
		return Result{}, errors.New("SecItemDelete failed")
	}
	var all []byte
	var want []string
	for range 3 {
		writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
		current := authorityPEM(t, certPath)
		if err := runOp(t, "install", o, stuck, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		fb.store = append(fb.store, parsed(t, current)...)
		all, want = append(all, current...), append(want, "seed "+fingerprintOf(t, current))
		if !bytes.Equal(recordOf(t, o), all) {
			t.Fatalf("the record does not name all %d trusted roots", len(want))
		}
	}
	if err := os.Remove(certPath); err != nil {
		t.Fatal(err)
	}
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fb.uninstalled, want) {
		t.Errorf("untrusted %v, want %v", fb.uninstalled, want)
	}
}

// Without a record of it nothing is trusted, deleted or removed.
func TestUnwritableRecordChangesNothing(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"install", "uninstall", "new-certificate"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			current := authorityPEM(t, certPath)
			if err := os.WriteFile(o.Record.Dir, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			o.Record.Dir = filepath.Join(o.Record.Dir, "below a file")
			fb := &fakeBackend{store: parsed(t, current)}
			if err := runOp(t, op, o, fb.backend(), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "recording the certificate") {
				t.Fatalf("err = %v, want the failed write", err)
			}
			if len(fb.installed)+len(fb.uninstalled) != 0 {
				t.Errorf("installs %v, uninstalls %v; want no change", fb.installed, fb.uninstalled)
			}
			if _, err := os.Stat(certPath); err != nil {
				t.Errorf("the certificate is gone: %v", err)
			}
		})
	}
}

// One recorded certificate that is not the product's is named, once, and taken off
// the list. The others on it are removed, and stay recorded until they are gone.
func TestRefusedCertificateKeepsTheOthers(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"install", "uninstall", "new-certificate"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			earlier := authorityPEM(t, certPath)
			writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
			// The product's name, but not the shape it generates.
			refused := unconstrainedCert(t, o.Cert.CommonName, true)
			record(t, o, refused.pem, earlier)
			fb := &fakeBackend{store: append(parsed(t, earlier), refused)}
			stuck := fb.backend()
			stuck.uninstall = func(context.Context, string, certData) (Result, error) {
				return Result{}, errors.New("SecItemDelete failed")
			}
			var out bytes.Buffer
			_ = runOp(t, op, o, stuck, &out)
			if got := strings.Count(out.String(), Fingerprint(refused.cert)+"."); got == 0 ||
				strings.Contains(out.String(), "Still trusted: SHA-256 "+Fingerprint(refused.cert)) {
				t.Errorf("the refused certificate is not named once:\n%s", out.String())
			}
			if list := recordOf(t, o); !bytes.HasPrefix(list, earlier) || bytes.Contains(list, refused.pem) {
				t.Error("the record does not name what could not be removed, or still names the refused one")
			}

			if op == "new-certificate" { // the first run deleted it
				writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
			}
			if err := runOp(t, op, o, fb.backend(), &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(fb.uninstalled, []string{"seed " + fingerprintOf(t, earlier)}) {
				t.Errorf("untrusted %v, want the accepted one", fb.uninstalled)
			}
			if bytes.Contains(recordOf(t, o), earlier) {
				t.Error("the record still names the removed certificate")
			}
		})
	}
}

// A full record refuses another certificate to trust, and never a removal.
func TestFullRecord(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	var store []certData
	var pems [][]byte
	for range maxRecorded {
		writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
		pems = append(pems, authorityPEM(t, certPath))
		store = append(store, parsed(t, pems[len(pems)-1])...)
	}
	record(t, o, pems...)
	writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
	fb := &fakeBackend{store: append(store, parsed(t, authorityPEM(t, certPath))...)}
	err := runOp(t, "install", o, fb.backend(), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "already names 32") || len(fb.installed)+len(fb.uninstalled) != 0 {
		t.Fatalf("err = %v, installs %v; want a refusal that changes nothing", err, fb.installed)
	}
	if err = runOp(t, "uninstall", o, fb.backend(), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(fb.uninstalled) != maxRecorded+1 {
		t.Errorf("untrusted %d, want all %d", len(fb.uninstalled), maxRecorded+1)
	}
}

// A run that is cut off once the certificate is deleted leaves a record of its
// authority, also when nothing had recorded it, so an uninstall still ends it.
func TestNewCertificateCutOff(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	current := authorityPEM(t, certPath)
	fb := &fakeBackend{store: parsed(t, current)}
	b := fb.backend()
	b.uninstall = func(context.Context, string, certData) (Result, error) { panic("cut off") }
	func() {
		defer func() { _ = recover() }()
		_ = runOp(t, "new-certificate", o, b, &bytes.Buffer{})
	}()
	if _, err := os.Stat(certPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cut off before the certificate was deleted: %v", err)
	}
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fb.uninstalled, []string{"seed " + fingerprintOf(t, current)}) {
		t.Errorf("untrusted %v, want the authority of the deleted certificate", fb.uninstalled)
	}
}

// Where this package cannot tell what is trusted, the record stays.
func TestUnsupportedPlatformKeepsTheRecord(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"uninstall", "new-certificate"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			current := authorityPEM(t, certPath)
			record(t, o, current)
			b := (&fakeBackend{}).backend()
			b.trusted = func(context.Context, string, string) ([]certData, []string, error) {
				return nil, nil, ErrUnsupportedPlatform
			}
			var out bytes.Buffer
			if err := runOp(t, op, o, b, &out); (err != nil) != (op == "uninstall") {
				t.Fatalf("err = %v", err)
			}
			if op == "new-certificate" && (!strings.Contains(out.String(), "Could not check whether this computer trusts it") ||
				strings.Contains(out.String(), "did not hold")) {
				t.Errorf("the output claims to know what is trusted:\n%s", out.String())
			}
			if !bytes.Equal(recordOf(t, o), current) {
				t.Error("the record is gone")
			}
		})
	}
}

// An unprivileged --new-certificate deletes nothing while a recorded authority is
// trusted, or while it cannot tell.
func TestCheckUntrusted(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		listErr error
		want    string
	}{
		"an earlier one is trusted": {want: "still trusts the authority"},
		"no trust store":            {listErr: errors.New("no supported system CA directory found"), want: "no supported system CA directory found"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			earlier := authorityPEM(t, certPath)
			record(t, o, earlier)
			writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
			e := testEnv(&fakeBackend{store: parsed(t, earlier)}, "linux", 501)
			if tt.listErr != nil {
				e.backend.trusted = func(context.Context, string, string) ([]certData, []string, error) {
					return nil, nil, tt.listErr
				}
			}
			cli := CLI{Program: "seed", AdminCommand: true, Options: func(string) (CAOptions, error) { return o, nil }}
			err := cli.exec(t.Context(), &bytes.Buffer{}, Flags{NewCertificate: true}, e)
			for _, want := range []string{"nothing was deleted", tt.want, "delete " + certPath + " by hand"} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want it to say %q", err, want)
				}
			}
			if _, err = os.Stat(certPath); err != nil {
				t.Errorf("the certificate is gone: %v", err)
			}
		})
	}
}

// The new certificate is trusted before the old one is removed: macOS asks for a
// password when the last trusted certificate goes.
func TestInstallCATrustsBeforeItRemoves(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	previous := authorityPEM(t, certPath)
	record(t, o, previous)
	writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
	fb := &fakeBackend{store: parsed(t, previous)}
	b := fb.backend()
	uninstall := b.uninstall
	b.uninstall = func(ctx context.Context, name string, cd certData) (Result, error) {
		if len(fb.installed) != 1 {
			t.Error("the old certificate was removed before the new one was trusted")
		}
		if recorded := recordOf(t, o); !bytes.Equal(recorded, slices.Concat(previous, authorityPEM(t, certPath))) {
			t.Error("the record does not name both certificates before one is removed")
		}
		return uninstall(ctx, name, cd)
	}
	if err := runOp(t, "install", o, b, &bytes.Buffer{}); err != nil || len(fb.uninstalled) != 1 {
		t.Fatalf("err = %v, untrusted %v", err, fb.uninstalled)
	}
}

// Without the privilege to read the record, a run stops with the way to get it
// before it touches the trust store.
func TestUnreadableRecordStopsBeforeTheTrustStore(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	for _, op := range []string{"install", "uninstall", "new-certificate"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			current := authorityPEM(t, certPath)
			record(t, o, current)
			if err := os.Chmod(filepath.Join(o.Record.Dir, recordFileName), 0); err != nil {
				t.Fatal(err)
			}
			fb := &fakeBackend{store: parsed(t, current)}
			err := runOp(t, op, o, fb.backend(), &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), "with sudo") {
				t.Fatalf("err = %v, want sudo as the next step", err)
			}
			if len(fb.installed)+len(fb.uninstalled) != 0 {
				t.Fatalf("installs %v, uninstalls %v; want no change", fb.installed, fb.uninstalled)
			}
			if _, err = os.Stat(certPath); err != nil {
				t.Fatalf("the certificate is gone: %v", err)
			}
		})
	}
}

func TestRemoveByHand(t *testing.T) {
	t.Parallel()
	o := opts("")
	cert := unconstrainedCert(t, o.Cert.CommonName, true).cert
	for goos, want := range map[string][]string{
		"darwin":  {"Keychain Access", Fingerprint(cert)},
		"windows": {"certlm.msc", "serial number 09"},
		"linux":   {"update-ca-trust", Fingerprint(cert)},
	} {
		got := removeByHand(goos, cert)
		for _, part := range want {
			if !strings.Contains(got, part) {
				t.Errorf("removeByHand(%s) = %q, want it to name %s", goos, got, part)
			}
		}
	}
}

func runOp(t *testing.T, op string, o CAOptions, b backend, out *bytes.Buffer) error {
	t.Helper()
	switch op {
	case "install":
		return installCA(t.Context(), out, o, b, func() time.Time { return fixedNow })
	case "new-certificate":
		return newCertificate(t.Context(), out, o, b, "linux")
	default:
		return uninstallCA(t.Context(), out, o, b)
	}
}

func acceptAny(*x509.Certificate) error { return nil }

// makeForeignCert writes a parseable certificate that is not one the product
// generates.
func makeForeignCert(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "someone else"},
		NotBefore: fixedNow.Add(-time.Hour), NotAfter: fixedNow.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "foreign.crt")
	if err = os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// What bears the product's name but was never recorded here stays trusted and is
// named: it may be the same product's on another computer.
func TestOthersOfTheProductsNameStay(t *testing.T) {
	t.Parallel()
	const productCN = "The Seed Self-Signed"
	tests := map[string]struct {
		commonName   string
		selfSigned   bool
		noCN         bool
		wantReported bool
	}{
		"the product's on another computer":          {commonName: productCN, selfSigned: true, wantReported: true},
		"another product's":                          {commonName: "stemd", selfSigned: true},
		"the product's name, signed by someone else": {commonName: productCN},
		"a product without its own name":             {commonName: "localhost", selfSigned: true, noCN: true},
	}
	for name, tt := range tests {
		for _, op := range []string{"install", "uninstall", "new-certificate"} {
			t.Run(op+", "+name, func(t *testing.T) {
				t.Parallel()
				o, certPath := recordedOpts(t)
				if tt.noCN {
					o.Cert.CommonName = ""
					writeCertWith(t, filepath.Dir(certPath), o.Cert)
				}
				current := authorityPEM(t, certPath)
				other := unconstrainedCert(t, tt.commonName, tt.selfSigned)
				fb := &fakeBackend{store: append(parsed(t, current), other)}
				var out bytes.Buffer
				if err := runOp(t, op, o, fb.backend(), &out); err != nil {
					t.Fatal(err)
				}
				if slices.Contains(fb.uninstalled, "seed "+Fingerprint(other.cert)) {
					t.Error("it was untrusted")
				}
				if got := strings.Contains(out.String(), "Still trusted: SHA-256 "+Fingerprint(other.cert)); got != tt.wantReported {
					t.Errorf("reported = %v, want %v:\n%s", got, tt.wantReported, out.String())
				}
				if strings.Contains(out.String(), "Still trusted: SHA-256 "+fingerprintOf(t, current)) {
					t.Errorf("the product's own is reported as another's:\n%s", out.String())
				}
			})
		}
	}
}
