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
	"encoding/base64"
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

func readPEM(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A certificate file replaced after install-ca validated it is never what
// gets trusted or recorded: both use the bytes read once, and the record is
// written before the trust store changes.
func TestInstallCARecordsTheBytesItTrusts(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	validated := readPEM(t, certPath)
	var trusted, recordedAtTrust []byte
	b := backend{
		install: func(_ context.Context, _ string, cd certData) (Result, error) {
			writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
			trusted = cd.pem
			recordedAtTrust, _, _, _ = o.Record.Read(acceptAny)
			return Result{}, nil
		},
		uninstall: func(context.Context, string, certData) (Result, error) {
			t.Fatal("nothing was recorded, so nothing should be untrusted")
			return Result{}, nil
		},
		trusted: func(context.Context, string, string) ([]certData, error) { return nil, nil },
	}
	if err := installCA(t.Context(), &bytes.Buffer{}, o, b, func() time.Time { return fixedNow }); err != nil {
		t.Fatal(err)
	}
	recorded, _, found, err := o.Record.Read(acceptAny)
	if err != nil || !found {
		t.Fatalf("record after install: found %v, %v", found, err)
	}
	if bytes.Equal(readPEM(t, certPath), validated) {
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
			return readPEM(t, filepath.Join(dir, "server.crt"))
		}, wantUntrusted: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			current := readPEM(t, certPath)
			prev := tt.previous(t, o, current)
			if prev != nil {
				if err := o.Record.Write(prev); err != nil {
					t.Fatal(err)
				}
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
			if recorded, _, _, _ := o.Record.Read(acceptAny); !bytes.Equal(recorded, current) {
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
			foreign := readPEM(t, makeForeignCert(t))
			if err := o.Record.Write(foreign); err != nil {
				t.Fatal(err)
			}
			old := oldShapeCert(t, "The Seed Self-Signed", true)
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
			for _, want := range []string{"Ignoring the trust record", "Still trusted: SHA-256 " + Fingerprint(old.cert)} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
			}
		})
	}
}

// An uninstall ends the trust in the recorded certificate and in the served one,
// which an install that was cut off trusted without a record.
func TestUninstallCARemovesWhatWasTrusted(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	fb := &fakeBackend{}
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend()); err != nil || len(fb.uninstalled) != 0 {
		t.Fatalf("uninstall with nothing trusted: %v, untrusted %v", err, fb.uninstalled)
	}

	recorded := readPEM(t, certPath)
	if err := o.Record.Write(recorded); err != nil {
		t.Fatal(err)
	}
	writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
	served := readPEM(t, certPath)
	fb.store = append(parsed(t, recorded), parsed(t, served)...)
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend()); err != nil {
		t.Fatal(err)
	}
	want := []string{"seed " + fingerprintOf(t, recorded), "seed " + fingerprintOf(t, served)}
	if !slices.Equal(fb.uninstalled, want) {
		t.Fatalf("untrusted %v, want %v", fb.uninstalled, want)
	}
	if _, _, found, _ := o.Record.Read(acceptAny); found {
		t.Fatal("the record survived uninstall")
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
			earlier := readPEM(t, filepath.Join(earlierDir, "server.crt"))
			if err := o.Record.Write(earlier); err != nil {
				t.Fatal(err)
			}
			fb := &fakeBackend{store: []certData{oldShapeCert(t, o.Cert.CommonName, true)}, err: tt.backendErr}
			var want []string
			current := readPEM(t, certPath)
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
			recorded, _, found, readErr := o.Record.Read(acceptAny)
			if readErr != nil || found != (tt.backendErr != nil) {
				t.Errorf("recorded = %v, %v; the record goes only with the trust", found, readErr)
			}
			if found && !bytes.Equal(recorded, current) {
				t.Error("the record does not name the authority that is still trusted, whose certificate is deleted")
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

// A product without its own common name has only its record: uninstall removes
// that root and no other.
func TestUninstallCAWithoutACommonNameUsesTheRecord(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	o.Cert.CommonName = ""
	recorded := writeCertWith(t, filepath.Dir(certPath), o.Cert)
	if err := o.Record.Write(recorded); err != nil {
		t.Fatal(err)
	}
	fb := &fakeBackend{store: append(parsed(t, recorded), oldShapeCert(t, "localhost", true))}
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
			previous := readPEM(t, certPath)
			if err := o.Record.Write(previous); err != nil {
				t.Fatal(err)
			}
			writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
			current := readPEM(t, certPath)
			fb := &fakeBackend{store: append(parsed(t, previous), parsed(t, current)...)}
			b := fb.backend()
			b.uninstall = func(context.Context, string, certData) (Result, error) {
				return Result{}, errors.New("SecItemDelete failed")
			}
			var out bytes.Buffer
			err := runOp(t, op, o, b, &out)
			if recorded, _, _, _ := o.Record.Read(acceptAny); !bytes.Equal(recorded, previous) {
				t.Fatal("the record does not name the old root, which is still trusted")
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
			if recorded, _, _, _ := o.Record.Read(acceptAny); !bytes.Equal(recorded, current) {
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
			certs := map[string][]byte{"recorded": readPEM(t, certPath)}
			if err := o.Record.Write(certs["recorded"]); err != nil {
				t.Fatal(err)
			}
			writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
			certs["served"] = readPEM(t, certPath)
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
			if recorded, _, _, _ := o.Record.Read(acceptAny); !bytes.Equal(recorded, certs[stays]) {
				t.Error("the record does not name the one that stays")
			}
		})
	}
}

// The new certificate is trusted before the old one is removed: macOS asks for a
// password when the last trusted certificate goes.
func TestInstallCATrustsBeforeItRemoves(t *testing.T) {
	t.Parallel()
	o, certPath := recordedOpts(t)
	previous := readPEM(t, certPath)
	if err := o.Record.Write(previous); err != nil {
		t.Fatal(err)
	}
	writeServerCert(t, filepath.Dir(certPath), fixedNow.Add(time.Hour))
	fb := &fakeBackend{store: parsed(t, previous)}
	b := fb.backend()
	uninstall := b.uninstall
	b.uninstall = func(ctx context.Context, name string, cd certData) (Result, error) {
		if len(fb.installed) != 1 {
			t.Error("the old certificate was removed before the new one was trusted")
		}
		if recorded, _, _, _ := o.Record.Read(acceptAny); !bytes.Equal(recorded, previous) {
			t.Error("the record does not name the certificate that is about to be removed")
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
			current := readPEM(t, certPath)
			if err := o.Record.Write(current); err != nil {
				t.Fatal(err)
			}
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
	cert := oldShapeCert(t, o.Cert.CommonName, true).cert
	for goos, want := range map[string][]string{
		"darwin":  {"Keychain Access", Fingerprint(cert)},
		"windows": {"certlm.msc", "serial number 9"},
		"linux":   {"update-ca-trust", Fingerprint(cert)},
	} {
		got := removeByHand(goos, o, cert)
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
				current := readPEM(t, certPath)
				other := oldShapeCert(t, tt.commonName, tt.selfSigned)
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

func TestParseListed(t *testing.T) {
	t.Parallel()
	own := oldShapeCert(t, "The Seed Self-Signed", true)
	other := oldShapeCert(t, "stemd", true)
	b64 := func(cd certData) string { return base64.StdEncoding.EncodeToString(cd.cert.Raw) }
	out := []byte("noise\r\ncert=" + b64(own) + "\r\ncert=" + b64(other) + "\ncert=!!notbase64\ncert=Zm9v\n")
	got := parseListed(out, "The Seed Self-Signed")
	if len(got) != 1 || !got[0].cert.Equal(own.cert) {
		t.Fatalf("parseListed = %d certificates, want only the named one", len(got))
	}
}

// The common name travels in the environment, never into the script, so a
// name with quotes or `$(...)` cannot change what PowerShell runs.
func TestPowershellListCmd(t *testing.T) {
	t.Parallel()
	const name = `x'; Remove-Item C:\ -Recurse; '$(evil)`
	args, env := powershellListCmd(name)
	if args[len(args)-1] != listScript || strings.Contains(strings.Join(args, " "), name) {
		t.Errorf("argv must be the constant script: %q", args)
	}
	if want := []string{"TRUSTSTORE_CN=" + name}; !slices.Equal(env, want) {
		t.Errorf("env = %q, want %q", env, want)
	}
	if !strings.Contains(listScript, "-ceq $want") {
		t.Error("the script must compare the name exactly")
	}
}
