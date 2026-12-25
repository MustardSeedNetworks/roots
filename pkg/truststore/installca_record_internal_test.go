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
// on: the product's own roots are found in the trust store instead. A product
// without its own common name has nothing else to go by, so there it stops
// both directions.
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
			if !slices.Equal(fb.uninstalled, []string{"seed " + Fingerprint(old.cert)}) {
				t.Fatalf("untrusted %v, want only the product's own root", fb.uninstalled)
			}
			if !strings.Contains(out.String(), "Ignoring the trust record") {
				t.Errorf("the refused record was not reported:\n%s", out.String())
			}
		})
	}
}

// Uninstall removes every root the product trusted, recorded or not, and never
// the certificate the daemon serves now by name: it may never have been
// trusted.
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
	unrecorded := oldShapeCert(t, "The Seed Self-Signed", true)
	fb.store = append(parsed(t, recorded), unrecorded)
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend()); err != nil {
		t.Fatal(err)
	}
	want := []string{"seed " + fingerprintOf(t, recorded), "seed " + Fingerprint(unrecorded.cert)}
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
			if tt.current {
				current := readPEM(t, certPath)
				fb.store, want = append(fb.store, parsed(t, current)...), append(want, "seed "+fingerprintOf(t, current))
			}
			if tt.recorded {
				fb.store, want = append(fb.store, parsed(t, earlier)...), append(want, "seed "+fingerprintOf(t, earlier))
			}

			var out bytes.Buffer
			err := newCertificate(t.Context(), &out, o, fb.backend(), "linux")
			if _, statErr := os.Stat(certPath); !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("the certificate is still there: %v", statErr)
			}
			if !slices.Equal(fb.uninstalled, want) {
				t.Errorf("untrusted %q, want %q", fb.uninstalled, want)
			}
			_, _, found, readErr := o.Record.Read(acceptAny)
			if readErr != nil || found != (tt.backendErr != nil) {
				t.Errorf("recorded = %v, %v; the record goes only with the trust", found, readErr)
			}
			if !errors.Is(err, tt.backendErr) {
				t.Fatalf("err = %v, want %v", err, tt.backendErr)
			}
			if tt.backendErr != nil {
				for _, part := range []string{"the certificate is deleted", "the store is locked", "restart seed", "install-ca --uninstall"} {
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
	fb := &fakeBackend{store: []certData{oldShapeCert(t, "localhost", true)}}
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fb.uninstalled, []string{"seed " + fingerprintOf(t, recorded)}) {
		t.Fatalf("untrusted %v, want only the recorded root", fb.uninstalled)
	}
}

// An old root that cannot be removed never stands in the way of trusting the
// certificate the service serves now, but it does stop an uninstall, which
// keeps the record so a later run can finish.
func TestOldRootThatCannotBeRemoved(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"install", "uninstall"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			previous := oldShapeCert(t, "The Seed Self-Signed", true)
			if err := o.Record.Write(readPEM(t, certPath)); err != nil {
				t.Fatal(err)
			}
			fb := &fakeBackend{store: []certData{previous}}
			b := fb.backend()
			b.uninstall = func(context.Context, string, certData) (Result, error) {
				return Result{}, errors.New("SecItemDelete failed")
			}
			var out bytes.Buffer
			err := runOp(t, op, o, b, &out)
			if _, _, found, _ := o.Record.Read(acceptAny); !found {
				t.Fatal("the record is gone although an old root is still trusted")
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
			for _, want := range []string{"Warning: ", "SecItemDelete failed", "To remove the old one", "Trusted "} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
			}
			if strings.Contains(out.String(), "Next:") {
				t.Errorf("the warning gives two next steps:\n%s", out.String())
			}
		})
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
	for goos, want := range map[string]string{
		"darwin": "Keychain Access", "windows": "certlm.msc", "linux": "update-ca-trust",
	} {
		if got := removeByHand(goos, o); !strings.Contains(got, want) {
			t.Errorf("removeByHand(%s) = %q, want it to name %s", goos, got, want)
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

// With no record, a root an install-ca from before records trusted is
// removed if the product could have generated it, whatever its shape; a
// certificate it could not have generated is never touched.
func TestUnrecordedRootsAreCleanedUp(t *testing.T) {
	t.Parallel()
	const productCN = "The Seed Self-Signed"
	tests := []struct {
		name        string
		op          string
		store       func(t *testing.T, current certData) []certData
		noCN        bool
		wantRemoved int
	}{
		{"uninstall removes an old-shape root", "uninstall",
			func(t *testing.T, _ certData) []certData { return []certData{oldShapeCert(t, productCN, true)} }, false, 1},
		{"uninstall removes the served certificate", "uninstall",
			func(_ *testing.T, current certData) []certData { return []certData{current} }, false, 1},
		{"install replaces an old-shape root", "install",
			func(t *testing.T, _ certData) []certData { return []certData{oldShapeCert(t, productCN, true)} }, false, 1},
		{"install keeps the certificate it is trusting", "install",
			func(_ *testing.T, current certData) []certData { return []certData{current} }, false, 0},
		{"another product's root", "uninstall",
			func(t *testing.T, _ certData) []certData { return []certData{oldShapeCert(t, "stemd", true)} }, false, 0},
		{"the product's name, signed by someone else", "uninstall",
			func(t *testing.T, _ certData) []certData { return []certData{oldShapeCert(t, productCN, false)} }, false, 0},
		{"a product without its own name", "uninstall",
			func(t *testing.T, _ certData) []certData { return []certData{oldShapeCert(t, "localhost", true)} }, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o, certPath := recordedOpts(t)
			if tt.noCN {
				o.Cert.CommonName = ""
			}
			current, err := loadCert(certPath)
			if err != nil {
				t.Fatal(err)
			}
			fb := &fakeBackend{store: tt.store(t, current)}
			if tt.op == "install" {
				err = installCA(t.Context(), &bytes.Buffer{}, o, fb.backend(), func() time.Time { return fixedNow })
			} else {
				err = uninstallCA(t.Context(), &bytes.Buffer{}, o, fb.backend())
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(fb.uninstalled) != tt.wantRemoved {
				t.Fatalf("untrusted %v, want %d", fb.uninstalled, tt.wantRemoved)
			}
			for _, cd := range fb.store {
				removed := slices.Contains(fb.uninstalled, "seed "+Fingerprint(cd.cert))
				if removed != (tt.wantRemoved > 0) {
					t.Errorf("certificate %s removed = %v", cd.cert.Subject.CommonName, removed)
				}
			}
		})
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
