// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

var fixedNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// writeServerCert writes a server certificate and its authority as
// <dir>/server.crt and returns the authority.
func writeServerCert(t *testing.T, dir string, notAfter time.Time) *x509.Certificate {
	t.Helper()
	return writeCertNaming(t, dir, notAfter, "localhost", "seed.local")
}

// writeCertNaming is writeServerCert for certificates that name names.
func writeCertNaming(t *testing.T, dir string, notAfter time.Time, names ...string) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(42),
		Subject:               pkix.Name{CommonName: "The Seed Self-Signed"},
		NotBefore:             fixedNow.Add(-time.Hour),
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		// The shape httpserver generates: install-ca trusts nothing else.
		MaxPathLenZero:              true,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         names,
		PermittedIPRanges: []*net.IPNet{
			{IP: net.IPv4(127, 0, 0, 1).To4(), Mask: net.CIDRMask(32, 32)},
			{IP: net.IPv6loopback, Mask: net.CIDRMask(128, 128)},
		},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	// Nobody serves with it here, so the authority's key does for it too.
	served, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(43), Subject: pkix.Name{CommonName: names[0]},
		NotBefore: tmpl.NotBefore, NotAfter: notAfter,
		DNSNames: names, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.IPv6loopback},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, authority, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	data := slices.Concat(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: served}), PEM(authority))
	if err := os.WriteFile(filepath.Join(dir, httpserver.DefaultCertFileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return authority
}

// newCertData builds a real, parsed certificate.
func newCertData(t *testing.T) certData {
	t.Helper()
	dir := t.TempDir()
	writeServerCert(t, dir, fixedNow.Add(time.Hour))
	cd, err := loadCert(filepath.Join(dir, "server.crt"))
	if err != nil {
		t.Fatal(err)
	}
	return cd
}

type fakeBackend struct {
	store       []certData
	installed   []string
	uninstalled []string
	pem         []byte
	err         error
}

func (f *fakeBackend) backend() backend {
	return backend{
		install: func(_ context.Context, name string, cd certData) (Result, error) {
			f.installed = append(f.installed, name+" "+Fingerprint(cd.cert))
			f.pem = cd.pem
			return Result{Stores: []string{"Fake store"}}, f.err
		},
		uninstall: func(_ context.Context, name string, cd certData) (Result, error) {
			f.uninstalled = append(f.uninstalled, name+" "+Fingerprint(cd.cert))
			return Result{Stores: []string{"Fake store"}}, f.err
		},
		trusted: func(_ context.Context, _, commonName string) ([]certData, []string, error) {
			var named []certData
			for _, cd := range f.store {
				if cd.cert.Subject.CommonName == commonName {
					named = append(named, cd)
				}
			}
			return named, nil, nil
		},
	}
}

func opts(dir string) CAOptions {
	return CAOptions{
		Product:   "seed",
		Locator:   httpserver.Locator{Dir: dir, Getenv: func(string) string { return "" }},
		StartHint: "`seed web`",
		Port:      8443,
		Cert:      httpserver.CertOptions{CommonName: "The Seed Self-Signed", DNSNames: []string{"localhost", "seed.local"}},
	}
}

func TestInstallCA_Summary(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert := writeServerCert(t, dir, fixedNow.Add(24*time.Hour))
	fb := &fakeBackend{}
	var out bytes.Buffer

	if err := installCA(t.Context(), &out, opts(dir), fb.backend(), func() time.Time { return fixedNow }); err != nil {
		t.Fatalf("installCA: %v", err)
	}
	wantPath := filepath.Join(dir, "server.crt")
	if len(fb.installed) != 1 || fb.installed[0] != "seed "+Fingerprint(cert) {
		t.Fatalf("installed = %q, want one call for the certificate that was fingerprinted", fb.installed)
	}
	// The backend receives the canonical encoding of the parsed certificate,
	// not the file's bytes.
	if want := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}); !bytes.Equal(fb.pem, want) {
		t.Errorf("backend received %q, want canonical PEM of the fingerprinted DER", fb.pem)
	}
	for _, want := range []string{
		wantPath,
		"The Seed Self-Signed",
		"localhost, seed.local, 127.0.0.1",
		Fingerprint(cert),
		"Fake store",
		"https://localhost:8443/__version",
		"tlsFingerprint",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("summary missing %q:\n%s", want, out.String())
		}
	}
}

func TestInstallCA_Errors(t *testing.T) {
	t.Parallel()
	missing := t.TempDir()
	expired := t.TempDir()
	writeServerCert(t, expired, fixedNow.Add(-time.Hour))
	garbage := t.TempDir()
	if err := os.WriteFile(filepath.Join(garbage, "server.crt"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	good := t.TempDir()
	writeServerCert(t, good, fixedNow.Add(time.Hour))

	tests := []struct {
		name      string
		opts      CAOptions
		backend   error
		wantIn    []string
		wantCalls int
	}{
		{
			name:   "missing names the path, the cause and the next step",
			opts:   opts(missing),
			wantIn: []string{filepath.Join(missing, "server.crt"), "has not generated one", "start `seed web` once", "--cert", "sudo drops environment"},
		},
		{
			name:   "expired",
			opts:   opts(expired),
			wantIn: []string{"expired on 2026-11-30", "Next:", "start `seed web`"},
		},
		{
			name:   "not a certificate",
			opts:   opts(garbage),
			wantIn: []string{"cannot use", "not a valid PEM", "Next: pass --cert"},
		},
		{
			name:      "backend failure shows the cause",
			opts:      opts(good),
			backend:   errors.New("security add-trusted-cert: boom"),
			wantIn:    []string{"trusting the certificate failed", "boom", "Next:"},
			wantCalls: 1,
		},
		{
			name:      "unsupported platform",
			opts:      opts(good),
			backend:   ErrUnsupportedPlatform,
			wantIn:    []string{"no trust-store support", "by hand"},
			wantCalls: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fb := &fakeBackend{err: tt.backend}
			var out bytes.Buffer
			err := installCA(t.Context(), &out, tt.opts, fb.backend(), func() time.Time { return fixedNow })
			if err == nil {
				t.Fatal("installCA = nil, want an error")
			}
			for _, want := range tt.wantIn {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error missing %q:\n%s", want, err)
				}
			}
			if out.Len() != 0 {
				t.Errorf("a failure wrote to the success writer: %q", out.String())
			}
			if len(fb.installed) != tt.wantCalls {
				t.Errorf("backend calls = %d, want %d", len(fb.installed), tt.wantCalls)
			}
		})
	}
}

func TestInstallCA_NotFoundListsEveryCandidate(t *testing.T) {
	t.Parallel()
	a, b := t.TempDir(), t.TempDir()
	o := opts("")
	o.Locator.Candidates = []string{a, b}
	err := installCA(t.Context(), &bytes.Buffer{}, o, (&fakeBackend{}).backend(), time.Now)
	for _, dir := range []string{a, b} {
		if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, "server.crt")) {
			t.Errorf("error does not name %s: %v", dir, err)
		}
	}
}

func TestUninstallCA(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeServerCert(t, dir, fixedNow.Add(time.Hour))
	fb := &fakeBackend{}
	var out bytes.Buffer
	if err := uninstallCA(t.Context(), &out, opts(dir), fb.backend()); err != nil {
		t.Fatalf("uninstallCA: %v", err)
	}
	if len(fb.uninstalled) != 1 || len(fb.installed) != 0 {
		t.Errorf("calls: uninstalled=%q installed=%q", fb.uninstalled, fb.installed)
	}
	if !strings.Contains(out.String(), "Removed") || !strings.Contains(out.String(), "Fake store") {
		t.Errorf("summary = %q", out.String())
	}

	fb = &fakeBackend{err: errors.New("denied")}
	if err := uninstallCA(t.Context(), &bytes.Buffer{}, opts(dir), fb.backend()); err == nil ||
		!strings.Contains(err.Error(), "removing the certificate from the trust store failed") {
		t.Errorf("error = %v", err)
	}
}

// Nothing is said to be removed when only a part of the trust store outside this
// computer's own holds the certificate.
func TestUninstallCAOfACertificateTrustedOnlyElsewhere(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeServerCert(t, dir, fixedNow.Add(time.Hour))
	b := (&fakeBackend{}).backend()
	b.uninstall = func(context.Context, string, certData) (Result, error) {
		return Result{Skipped: []string{"Fake store: certificate not present"}, Elsewhere: "it comes from group policy"}, nil
	}
	var out bytes.Buffer
	if err := uninstallCA(t.Context(), &out, opts(dir), b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"was not in this computer's own trust store", "still trusts the certificate", "it comes from group policy."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Removed") {
		t.Errorf("says it removed one:\n%s", out.String())
	}
}

func TestPrintFingerprint(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert := writeServerCert(t, dir, fixedNow.Add(time.Hour))
	var out bytes.Buffer
	if err := PrintFingerprint(&out, opts(dir)); err != nil {
		t.Fatalf("PrintFingerprint: %v", err)
	}
	if got, want := out.String(), Fingerprint(cert)+"\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	if err := PrintFingerprint(&out, opts(t.TempDir())); err == nil {
		t.Error("PrintFingerprint with no certificate = nil, want an error")
	}
}

func TestFingerprintFormat(t *testing.T) {
	t.Parallel()
	cert := writeServerCert(t, t.TempDir(), fixedNow.Add(time.Hour))
	fp := Fingerprint(cert)
	parts := strings.Split(fp, ":")
	if len(parts) != 32 || fp != strings.ToUpper(fp) {
		t.Errorf("fingerprint %q is not 32 uppercase colon-separated bytes", fp)
	}
}

func TestNeedsElevation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		euid int
		err  error
		want bool
	}{
		{"permission error as root", 0, fs.ErrPermission, true},
		{"any failure as non-root unix", 501, errors.New("security: SecTrustSettingsSetTrustSettings"), true},
		{"non-permission failure as root", 0, errors.New("update-ca-certificates: exit 1"), false},
		{"other failure on Windows, which has no user id", -1, errors.New("add to LocalMachine\\Root"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := needsElevation(tt.euid, tt.err); got != tt.want {
				t.Errorf("needsElevation = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestElevationHint(t *testing.T) {
	t.Parallel()
	if got := elevationHint("linux"); !strings.Contains(got, "with sudo") {
		t.Errorf("unix hint = %q", got)
	}
	if got := elevationHint("windows"); !strings.Contains(got, "PowerShell as administrator") || strings.Contains(got, "sudo") {
		t.Errorf("windows hint = %q", got)
	}
}

// Extra blocks and trailing data are how a file can parse one way for the
// fingerprint and another for the installer; both are refused outright.
func TestInstallCA_RejectsAmbiguousFiles(t *testing.T) {
	t.Parallel()
	good := t.TempDir()
	writeServerCert(t, good, fixedNow.Add(time.Hour))
	goodPEM, err := os.ReadFile(filepath.Join(good, "server.crt"))
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	writeServerCert(t, other, fixedNow.Add(time.Hour))
	otherPEM, err := os.ReadFile(filepath.Join(other, "server.crt"))
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		content []byte
		ok      bool
	}{
		{"one block", goodPEM, true},
		{"trailing whitespace", append(append([]byte{}, goodPEM...), "\n \t\n"...), true},
		{"two certificates", append(append([]byte{}, goodPEM...), otherPEM...), false},
		{"certificate then a key block", append(append([]byte{}, goodPEM...), "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"...), false},
		{"trailing text", append(append([]byte{}, goodPEM...), "junk"...), false},
		{"leading block of another type", append([]byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"), goodPEM...), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "server.crt"), tt.content, 0o600); err != nil {
				t.Fatal(err)
			}
			fb := &fakeBackend{}
			err := installCA(t.Context(), &bytes.Buffer{}, opts(dir), fb.backend(), func() time.Time { return fixedNow })
			if tt.ok {
				if err != nil {
					t.Fatalf("installCA: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidCertificate) || len(fb.installed) != 0 {
				t.Errorf("error = %v, backend calls = %d; want ErrInvalidCertificate and no install", err, len(fb.installed))
			}
		})
	}
}

// install-ca runs as root. A certificate planted in the directory it is run
// from must never be trusted, even though the daemon would use it.
func TestInstallCA_NeverTrustsWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	writeServerCert(t, filepath.Join(root, "certs"), fixedNow.Add(time.Hour))
	fb := &fakeBackend{}
	o := opts("")
	err := installCA(t.Context(), &bytes.Buffer{}, o, fb.backend(), func() time.Time { return fixedNow })
	if err == nil || len(fb.installed) != 0 {
		t.Fatalf("err = %v, backend calls = %d; want a refusal and no install", err, len(fb.installed))
	}
	for _, want := range []string{"no certificate found", "--cert", "never searched"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q:\n%s", want, err)
		}
	}
}

func TestInstallCA_RefusesUntrustedInstalledDirectory(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("unix permission bits; Windows ACL checks are covered in pkg/securedir")
	}
	base := t.TempDir()
	dir := filepath.Join(base, "certs")
	writeServerCert(t, dir, fixedNow.Add(time.Hour))
	parent, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = parent.Close() }()
	if chmodErr := parent.Chmod("certs", 0o777); chmodErr != nil {
		t.Fatal(chmodErr)
	}

	o := opts("")
	o.Locator.Candidates = []string{dir}
	fb := &fakeBackend{}
	err = installCA(t.Context(), &bytes.Buffer{}, o, fb.backend(), func() time.Time { return fixedNow })
	if err == nil || len(fb.installed) != 0 {
		t.Fatalf("err = %v, backend calls = %d; want a refusal", err, len(fb.installed))
	}
	for _, want := range []string{"refusing to trust", filepath.Join(dir, "server.crt"), "not private", "Next:", "--cert"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q:\n%s", want, err)
		}
	}
}

// Windows has neither root nor a file mode for group and others.
func TestPrivateToUsesThePlatformsWords(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ goos, account, owner, others string }{
		{"linux", "", "root", "group or others"},
		{"linux", "stem", "root or the stem service account", "group or others"},
		{"darwin", "", "root", "group or others"},
		{"windows", "", "Administrators or SYSTEM", "Users or any other account"},
		{"windows", "stem", "Administrators or SYSTEM", "Users or any other account"},
	} {
		if owner, others := privateTo(tt.goos, tt.account); owner != tt.owner || others != tt.others {
			t.Errorf("privateTo(%q, %q) = %q, %q, want %q, %q", tt.goos, tt.account, owner, others, tt.owner, tt.others)
		}
	}
}

// The refusal reads as one sentence in the words of the system it runs on.
func TestLocateErrorAdvisesInThePlatformsWords(t *testing.T) {
	t.Parallel()
	o := opts("")
	refused := &httpserver.UntrustedError{Path: filepath.Join("certs", "server.crt"), Err: fs.ErrPermission}
	owner, others := privateTo(runtime.GOOS, o.Locator.ServiceAccount)
	want := "make certs and its parents owned by " + owner + " and not writable by " + others + ", or inspect"
	if got := locateError(o, refused).Error(); !strings.Contains(got, want) {
		t.Errorf("locateError = %q, want %q in it", got, want)
	}
}

func TestSecurityDeleteArgs(t *testing.T) {
	t.Parallel()
	cert := writeServerCert(t, t.TempDir(), fixedNow.Add(time.Hour))
	sum := sha256.Sum256(cert.Raw)
	want := []string{"delete-certificate", "-Z", strings.ToUpper(hex.EncodeToString(sum[:])), "-t", "/Library/Keychains/System.keychain"}
	if got := securityDeleteArgs(cert); !slices.Equal(got, want) {
		t.Errorf("securityDeleteArgs = %q, want %q", got, want)
	}
	for _, a := range securityDeleteArgs(cert) {
		if a == "-c" || a == cert.Subject.CommonName {
			t.Errorf("argv selects by name: %q", a)
		}
	}
}

// install-ca no longer trusts a CA left from before httpserver constrained
// its names (roots#308): nothing reaches the trust store.
func TestInstallCARefusesAnUnconstrainedCA(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(9), Subject: pkix.Name{CommonName: "old"},
		NotBefore: fixedNow.Add(-time.Hour), NotAfter: fixedNow.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, httpserver.DefaultCertFileName),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	fb := &fakeBackend{}
	err = installCA(t.Context(), &bytes.Buffer{}, opts(dir), fb.backend(), func() time.Time { return fixedNow })
	if !errors.Is(err, httpserver.ErrNotTrustable) || len(fb.installed) != 0 {
		t.Fatalf("err = %v, installs = %d; want ErrNotTrustable and nothing trusted", err, len(fb.installed))
	}
}

// install-ca trusts only the certificate the product generates for this host:
// the same certificate under another product's options, or another host's
// names, is refused and nothing reaches the trust store.
func TestInstallCATrustsOnlyTheProductsCertificate(t *testing.T) {
	t.Parallel()
	tests := map[string]httpserver.CertOptions{
		"another common name":  {CommonName: "stemd", DNSNames: []string{"localhost", "seed.local"}},
		"another host's names": {CommonName: "The Seed Self-Signed", DNSNames: []string{"localhost", "other.local"}},
		"no options":           {},
	}
	for name, cert := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeServerCert(t, dir, fixedNow.Add(time.Hour))
			o := opts(dir)
			o.Cert = cert
			fb := &fakeBackend{}
			err := installCA(t.Context(), &bytes.Buffer{}, o, fb.backend(), func() time.Time { return fixedNow })
			if !errors.Is(err, httpserver.ErrNotTrustable) || len(fb.installed) != 0 {
				t.Fatalf("err = %v, installs = %d; want ErrNotTrustable and nothing trusted", err, len(fb.installed))
			}
		})
	}
}

// A product that vets its own certificate (a service account owns the
// directory, which Locator refuses) hands install-ca the bytes it read, and
// install-ca trusts exactly those: the file is gone before the install runs.
func TestInstallCA_SourceSuppliesTheVettedBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert := writeServerCert(t, dir, fixedNow.Add(24*time.Hour))
	path := filepath.Join(dir, "server.crt")

	o := opts("")
	o.Source = func() (string, []byte, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", nil, err
		}
		return path, data, os.Remove(path)
	}
	fb := &fakeBackend{}
	var out bytes.Buffer
	if err := installCA(t.Context(), &out, o, fb.backend(), func() time.Time { return fixedNow }); err != nil {
		t.Fatalf("installCA: %v", err)
	}
	if len(fb.installed) != 1 || fb.installed[0] != "seed "+Fingerprint(cert) {
		t.Fatalf("installed = %q, want the certificate Source returned", fb.installed)
	}
	if !strings.Contains(out.String(), path) {
		t.Errorf("summary does not name the source path %s:\n%s", path, out.String())
	}
}

func TestInstallCA_SourceErrors(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		source func() (string, []byte, error)
		want   []string
	}{
		"not generated yet": {
			func() (string, []byte, error) {
				return "", nil, &httpserver.NotFoundError{Tried: []string{"/var/lib/seed/certs/server.crt"}}
			},
			[]string{"no certificate found", "/var/lib/seed/certs/server.crt", "`seed web`"},
		},
		"product refusal": {
			func() (string, []byte, error) { return "", nil, errors.New("owned by uid 1234") },
			[]string{"cannot look for the certificate", "owned by uid 1234"},
		},
		"product refusal with its own next step": {
			func() (string, []byte, error) {
				return "", nil, &Error{What: "refused server.crt", Why: "owned by uid 1234", Next: "run as root"}
			},
			[]string{"refused server.crt: owned by uid 1234\nNext: run as root"},
		},
		"not a certificate": {
			func() (string, []byte, error) { return "/var/lib/seed/certs/server.crt", []byte("junk"), nil },
			[]string{"cannot use /var/lib/seed/certs/server.crt as a certificate"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := opts("")
			o.Source = tc.source
			fb := &fakeBackend{}
			err := installCA(t.Context(), &bytes.Buffer{}, o, fb.backend(), func() time.Time { return fixedNow })
			if err == nil || len(fb.installed) != 0 {
				t.Fatalf("err = %v, backend calls = %d; want a refusal", err, len(fb.installed))
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error missing %q:\n%s", want, err)
				}
			}
		})
	}
}

func TestLocatedUsesTheJudgedBytes(t *testing.T) {
	t.Parallel()
	judged := newCertData(t)
	dir := t.TempDir()
	swapped := writeServerCert(t, dir, fixedNow.Add(time.Hour))
	loc := httpserver.Location{CertPath: filepath.Join(dir, httpserver.DefaultCertFileName), Cert: judged.pem}

	got, err := located(loc)
	if err != nil || !got.cert.Equal(judged.cert) {
		t.Fatalf("located() = %v, want the judged certificate, not the file swapped in at its path", err)
	}
	loc.Cert = nil
	if got, err = located(loc); err != nil || !got.cert.Equal(swapped) {
		t.Fatalf("located() without judged bytes = %v, want the file the operator named", err)
	}
}
