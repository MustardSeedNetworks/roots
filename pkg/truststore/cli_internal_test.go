// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// testCLI is a CLI over the certificate in dir. It records the --cert value
// Options was given.
func testCLI(dir string, gotCert *string) CLI {
	return CLI{
		Program: "seed",
		Usage:   "Usage: seed install-ca [flags]\n\nTrusts seed's certificate.\n\nFlags:\n",
		Options: func(certFile string) (CAOptions, error) {
			*gotCert = certFile
			o := opts(dir)
			o.Locator.CertFile = certFile
			return o, nil
		},
	}
}

func testEnv(fb *fakeBackend, goos string, euid int) env {
	return env{
		backend:    fb.backend(),
		now:        func() time.Time { return fixedNow },
		goos:       goos,
		euid:       euid,
		executable: func() (string, error) { return "/usr/local/bin/seed", nil },
	}
}

func TestCLIRunCommandLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		args      []string
		wantUsage bool
		wantOut   []string
	}{
		{name: "help", args: []string{"-h"}, wantOut: []string{"Trusts seed's certificate.", "-print-fingerprint", "-uninstall", "-cert", "-new-certificate"}},
		{name: "long help", args: []string{"--help"}, wantOut: []string{"Usage: seed install-ca"}},
		{name: "unknown flag", args: []string{"--force"}, wantUsage: true},
		{name: "stray argument", args: []string{"now"}, wantUsage: true},
		{name: "stray argument after a flag", args: []string{"--uninstall", "now"}, wantUsage: true},
		{name: "two actions", args: []string{"--uninstall", "--print-fingerprint"}, wantUsage: true},
		{name: "new certificate and another action", args: []string{"--new-certificate", "--uninstall"}, wantUsage: true},
		{name: "new certificate for a named file", args: []string{"--new-certificate", "--cert", "x.crt"}, wantUsage: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var gotCert string
			var out bytes.Buffer
			err := testCLI(t.TempDir(), &gotCert).Run(t.Context(), &out, tt.args)
			if tt.wantUsage {
				if !errors.Is(err, ErrUsage) {
					t.Fatalf("Run(%q) = %v, want ErrUsage", tt.args, err)
				}
				if !strings.Contains(err.Error(), "seed install-ca -h") {
					t.Errorf("usage error %q does not point at -h", err)
				}
				if out.Len() != 0 {
					t.Errorf("a bad command line wrote %q to stdout", out.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("Run(%q) = %v", tt.args, err)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output does not carry %q:\n%s", want, out.String())
				}
			}
		})
	}
}

// Run with --print-fingerprint goes through the real host environment and
// still changes nothing: it never reaches the trust store.
func TestCLIRunPrintFingerprint(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert := writeServerCert(t, dir, fixedNow.Add(time.Hour))
	var gotCert string
	var out bytes.Buffer
	path := filepath.Join(dir, "server.crt")
	if err := testCLI(t.TempDir(), &gotCert).Run(t.Context(), &out, []string{"--print-fingerprint", "--cert", path}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if gotCert != path {
		t.Errorf("Options got --cert %q, want %q", gotCert, path)
	}
	if got := strings.TrimSpace(out.String()); got != Fingerprint(cert) {
		t.Errorf("printed %q, want only the fingerprint %s", got, Fingerprint(cert))
	}
}

// --new-certificate deletes only a certificate the service generated, never the
// key or an operator's certificate, and touches no trust store that does not
// hold it.
func TestCLINewCertificate(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, dir string) (string, error) {
		t.Helper()
		var gotCert string
		var out bytes.Buffer
		fb := &fakeBackend{}
		err := testCLI(dir, &gotCert).exec(t.Context(), &out, Flags{NewCertificate: true}, testEnv(fb, "linux", 0))
		if len(fb.installed)+len(fb.uninstalled) > 0 {
			t.Errorf("changed the trust store: installed %q, uninstalled %q", fb.installed, fb.uninstalled)
		}
		return out.String(), err
	}

	t.Run("generated", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		authority := writeCertWith(t, dir, opts(dir).Cert)
		key := filepath.Join(dir, "server.key")
		if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := run(t, dir)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, fingerprintOf(t, authority)) || !strings.Contains(out, "restart seed") ||
			!strings.Contains(out, "trust the new one again") {
			t.Errorf("output does not name the old certificate and the next steps:\n%s", out)
		}
		if _, err = os.Stat(filepath.Join(dir, "server.crt")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the certificate is still there: %v", err)
		}
		if _, err = os.Stat(key); err != nil {
			t.Errorf("the key is gone: %v", err)
		}
	})
	t.Run("an operator's", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, "server.crt")
		if err := os.WriteFile(path, unconstrainedCert(t, "someone-else", true).pem, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := run(t, dir); !errors.Is(err, httpserver.ErrNotTrustable) {
			t.Errorf("err = %v, want a refusal; output:\n%s", err, out)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("the operator's certificate is gone: %v", err)
		}
	})
}

// Without a record only the deleted certificate's own authority is untrusted:
// others of that name may belong to another account's service. An unprivileged
// run cannot do that, so it deletes nothing while the authority is trusted.
func TestCLINewCertificateWithoutARecord(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		trusted, admin bool
		euid           int
		backendErr     error
		wantDeleted    bool
		wantUntrusted  int
		wantOut        []string // in the output, or in the error if there is one
		wantErr        bool
	}{
		"administrator":              {trusted: true, wantDeleted: true, wantUntrusted: 1, wantOut: []string{"Removed the previously", "password; this command waits", "Other computers"}},
		"administrator, not trusted": {wantDeleted: true, wantOut: []string{"did not hold its authority"}},
		"administrator, window unanswered": {trusted: true, backendErr: errors.New("nobody answered"), wantDeleted: true, wantUntrusted: 1, wantErr: true,
			wantOut: []string{"the certificate is deleted", "nobody answered", "restart seed", "Keychain Access"}},
		"user, not trusted": {admin: true, euid: 501, wantDeleted: true, wantOut: []string{"did not hold its authority"}},
		"user, trusted": {trusted: true, admin: true, euid: 501, wantErr: true,
			wantOut: []string{"nothing was deleted", "sudo /usr/local/bin/seed install-ca --uninstall --cert ", "by hand and restart seed", "Keychain Access"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			authority := writeCertWith(t, dir, opts(dir).Cert)
			fb := &fakeBackend{store: []certData{unconstrainedCert(t, opts(dir).Cert.CommonName, true)}, err: tt.backendErr}
			if tt.trusted {
				fb.store = append(fb.store, parsed(t, authority)...)
			}
			var gotCert string
			var out bytes.Buffer
			cli := testCLI(dir, &gotCert)
			cli.AdminCommand = tt.admin
			err := cli.exec(t.Context(), &out, Flags{NewCertificate: true}, testEnv(fb, "darwin", tt.euid))
			said := out.String()
			if err != nil {
				said = err.Error()
			}
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want one: %v", err, tt.wantErr)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(said, want) {
					t.Errorf("does not say %q:\n%s", want, said)
				}
			}
			_, statErr := os.Stat(filepath.Join(dir, "server.crt"))
			if deleted := errors.Is(statErr, fs.ErrNotExist); deleted != tt.wantDeleted {
				t.Errorf("deleted = %v, want %v", deleted, tt.wantDeleted)
			}
			if len(fb.uninstalled) != tt.wantUntrusted ||
				(tt.wantUntrusted == 1 && fb.uninstalled[0] != "seed "+fingerprintOf(t, authority)) {
				t.Errorf("untrusted %q, want only this certificate's authority: %v", fb.uninstalled, tt.wantUntrusted)
			}
		})
	}
}

func TestCLIExecChoosesTheAction(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		flags         Flags
		adminCommand  bool
		goos          string
		euid          int
		wantInstall   bool
		wantUninstall bool
		wantOut       string
		wantPrint     bool
	}{
		{name: "install as root", goos: "linux", euid: 0, wantInstall: true, wantOut: "Trusted "},
		{name: "uninstall as root", flags: Flags{Uninstall: true}, goos: "darwin", euid: 0, wantUninstall: true, wantOut: "Removed "},
		{name: "fingerprint", flags: Flags{PrintFingerprint: true}, adminCommand: true, goos: "linux", euid: 1000, wantPrint: true},
		{name: "unprivileged install without admin command acts", goos: "linux", euid: 1000, wantInstall: true, wantOut: "Trusted "},
		{name: "admin command as operator on macOS", adminCommand: true, goos: "darwin", euid: 501, wantOut: "sudo /usr/local/bin/seed install-ca --cert "},
		{name: "admin command for uninstall", flags: Flags{Uninstall: true}, adminCommand: true, goos: "linux", euid: 1000, wantOut: "install-ca --uninstall --cert "},
		{name: "admin command not as root", adminCommand: true, goos: "linux", euid: 0, wantInstall: true, wantOut: "Trusted "},
		{name: "admin command not on Windows", adminCommand: true, goos: "windows", euid: -1, wantInstall: true, wantOut: "Trusted "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cert := writeServerCert(t, dir, fixedNow.Add(time.Hour))
			var gotCert string
			c := testCLI(dir, &gotCert)
			c.AdminCommand = tt.adminCommand
			fb := &fakeBackend{}
			var out bytes.Buffer
			if err := c.exec(t.Context(), &out, tt.flags, testEnv(fb, tt.goos, tt.euid)); err != nil {
				t.Fatalf("exec: %v", err)
			}
			want := tt.wantOut
			if tt.wantPrint {
				want = Fingerprint(cert) + "\n"
			}
			if !strings.Contains(out.String(), want) {
				t.Errorf("output does not carry %q:\n%s", want, out.String())
			}
			waits := tt.goos == "darwin" && (tt.wantInstall || tt.wantUninstall)
			if got := strings.Contains(out.String(), "administrator's password"); got != waits {
				t.Errorf("password window announced = %v, want %v:\n%s", got, waits, out.String())
			}
			if got := len(fb.installed) == 1; got != tt.wantInstall {
				t.Errorf("installed = %q, want install %v", fb.installed, tt.wantInstall)
			}
			if got := slices.Contains(fb.uninstalled, "seed "+Fingerprint(cert)); got != tt.wantUninstall {
				t.Errorf("uninstalled = %q, want uninstall %v", fb.uninstalled, tt.wantUninstall)
			}
		})
	}
}

// --cert names the file itself, so there is nothing for sudo to lose and the
// unprivileged run acts (and fails on its own privilege) rather than printing.
func TestCLIExecCertSkipsTheAdminCommand(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeServerCert(t, dir, fixedNow.Add(time.Hour))
	var gotCert string
	c := testCLI(t.TempDir(), &gotCert)
	c.AdminCommand = true
	fb := &fakeBackend{}
	var out bytes.Buffer
	path := filepath.Join(dir, "server.crt")
	if err := c.exec(t.Context(), &out, Flags{Cert: path}, testEnv(fb, "darwin", 501)); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if len(fb.installed) != 1 || strings.Contains(out.String(), "sudo") {
		t.Errorf("installed %q, output %q: want a direct install", fb.installed, out.String())
	}
}

// The administrator command names the exact file, quoted for the shell,
// because sudo would resolve the data directory against root's home.
func TestCLIAdminCommandQuotesThePath(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "Application Support", "Seed")
	writeServerCert(t, dir, fixedNow.Add(time.Hour))
	var gotCert string
	c := testCLI(dir, &gotCert)
	c.AdminCommand = true
	e := testEnv(&fakeBackend{}, "darwin", 501)
	e.executable = func() (string, error) { return "", errors.New("no executable") }
	var out bytes.Buffer
	if err := c.exec(t.Context(), &out, Flags{}, e); err != nil {
		t.Fatalf("exec: %v", err)
	}
	want := "sudo seed install-ca --cert " + shellQuote(filepath.Join(dir, "server.crt"))
	if !strings.Contains(out.String(), want) || !strings.Contains(want, "'") {
		t.Errorf("output %q does not carry %q", out.String(), want)
	}
}

// Before the service has ever started there is no certificate; the operator
// is told to start it, not handed a sudo command that will fail.
func TestCLIAdminCommandBeforeTheCertificateExists(t *testing.T) {
	t.Parallel()
	var gotCert string
	c := testCLI(t.TempDir(), &gotCert)
	c.AdminCommand = true
	var out bytes.Buffer
	err := c.exec(t.Context(), &out, Flags{}, testEnv(&fakeBackend{}, "linux", 1000))
	if err == nil || !strings.Contains(err.Error(), "start `seed web`") {
		t.Errorf("err = %v, want the start-the-service next step", err)
	}
	if out.Len() != 0 {
		t.Errorf("output = %q, want nothing", out.String())
	}
}

func TestCLIExecReturnsTheOptionsError(t *testing.T) {
	t.Parallel()
	want := errors.New("no data directory")
	c := CLI{Program: "trellisd", Options: func(string) (CAOptions, error) { return CAOptions{}, want }}
	if err := c.exec(t.Context(), &bytes.Buffer{}, Flags{}, testEnv(&fakeBackend{}, "linux", 0)); !errors.Is(err, want) {
		t.Errorf("exec = %v, want %v", err, want)
	}
}

// A product with flags of its own shares the set and dispatches itself.
func TestFlagsRegisterSharesTheSet(t *testing.T) {
	t.Parallel()
	fs := flag.NewFlagSet("trellisd install-ca", flag.ContinueOnError)
	var f Flags
	f.Register(fs)
	service := fs.Bool("service", false, "")
	if err := fs.Parse([]string{"--service", "--uninstall", "--cert", "/x/server.crt"}); err != nil {
		t.Fatal(err)
	}
	if want := (Flags{Cert: "/x/server.crt", Uninstall: true}); f != want || !*service {
		t.Errorf("parsed %+v service=%v, want %+v service=true", f, *service, want)
	}
}

func TestShellQuote(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"/usr/local/bin/trellisd": "/usr/local/bin/trellisd",
		"/Users/op/Library/Application Support/Trellis/certs/server.crt": "'/Users/op/Library/Application Support/Trellis/certs/server.crt'",
		"/tmp/it's": `'/tmp/it'\''s'`,
	}
	for in, want := range tests {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

// An installer starts the service and trusts its certificate in one step; the
// service writes the certificate a moment later.
func TestCLIWaitsForTheCertificate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fb := &fakeBackend{}
	e := testEnv(fb, "linux", 0)
	clock := fixedNow
	e.now = func() time.Time { return clock }
	sleeps := 0
	e.sleep = func(_ context.Context, d time.Duration) error {
		if sleeps++; sleeps == 3 {
			writeServerCert(t, dir, fixedNow.Add(24*time.Hour))
		}
		clock = clock.Add(d)
		return nil
	}
	var gotCert string
	var out bytes.Buffer
	if err := testCLI(dir, &gotCert).exec(t.Context(), &out, Flags{Wait: time.Minute}, e); err != nil {
		t.Fatalf("install after the certificate appeared: %v", err)
	}
	if sleeps != 3 {
		t.Fatalf("slept %d times; want 3", sleeps)
	}

	// Without --wait, or once it runs out, the missing certificate is
	// install's own error, after no more than the wait.
	empty := t.TempDir()
	sleeps = 0
	e.sleep = func(_ context.Context, d time.Duration) error { sleeps++; clock = clock.Add(d); return nil }
	err := testCLI(empty, &gotCert).exec(t.Context(), &out, Flags{Wait: 2 * time.Second}, e)
	var missing *httpserver.NotFoundError
	if !errors.As(err, &missing) || sleeps != 4 {
		t.Fatalf("exec = %v after %d sleeps; want NotFoundError after 4", err, sleeps)
	}
}
