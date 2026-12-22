// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"bytes"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// serviceInstall is a packaged service's directory: <state>/certs/server.crt,
// all of it owned by the service account, as /var/lib/seed is.
type serviceInstall struct {
	account  string
	uid, gid int
	certs    string
	opts     CAOptions
}

func newServiceInstall(t *testing.T) serviceInstall {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("handing a directory to a service account needs root")
	}
	const name = "nobody"
	account, err := user.Lookup(name)
	if err != nil {
		t.Skipf("no %s account: %v", name, err)
	}
	uid, uidErr := strconv.Atoi(account.Uid)
	gid, gidErr := strconv.Atoi(account.Gid)
	if err = errors.Join(uidErr, gidErr); err != nil {
		t.Fatal(err)
	}
	s := serviceInstall{account: name, uid: uid, gid: gid, certs: filepath.Join(t.TempDir(), "state", "certs")}
	s.opts = opts("")
	s.opts.Locator.Candidates = []string{s.certs}
	s.opts.Locator.ServiceAccount = name
	return s
}

func (s serviceInstall) file() string { return filepath.Join(s.certs, httpserver.DefaultCertFileName) }

func (s serviceInstall) hand(t *testing.T, uid int) {
	t.Helper()
	for _, path := range []string{filepath.Dir(s.certs), s.certs, s.file()} {
		if err := os.Lchown(path, uid, s.gid); err != nil {
			t.Fatal(err)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func setMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	dir, err := os.OpenRoot(filepath.Dir(path))
	must(t, err)
	defer func() { _ = dir.Close() }()
	must(t, dir.Chmod(filepath.Base(path), mode))
}

func TestInstallCATrustsTheServiceAccountsCertificate(t *testing.T) {
	s := newServiceInstall(t)
	cert := writeServerCert(t, s.certs, fixedNow.Add(time.Hour))
	s.hand(t, s.uid)
	fb := &fakeBackend{}
	var out bytes.Buffer

	// The clock is read once the certificate is loaded, and before it is
	// trusted: the service swaps its file then.
	swap := func() time.Time {
		writeCertNaming(t, s.certs, fixedNow.Add(time.Hour), "localhost", "bank.example")
		return fixedNow
	}
	if err := installCA(t.Context(), &out, s.opts, fb.backend(), swap); err != nil {
		t.Fatalf("installCA: %v", err)
	}
	if len(fb.installed) != 1 || fb.installed[0] != "seed "+Fingerprint(cert) {
		t.Fatalf("installed %q, want the certificate that was judged, %s", fb.installed, Fingerprint(cert))
	}
	for _, want := range []string{Fingerprint(cert), "localhost, seed.local, 127.0.0.1, ::1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output does not name %q:\n%s", want, out.String())
		}
	}
}

func TestInstallCARefusesWhatTheServiceAccountDoesNotVouchFor(t *testing.T) {
	tests := map[string]struct {
		change func(t *testing.T, s *serviceInstall)
		want   error
	}{
		"no service account named": {func(_ *testing.T, s *serviceInstall) {
			s.opts.Locator.ServiceAccount = ""
		}, securedir.ErrUntrustedOwner},
		"an account this host does not have": {func(_ *testing.T, s *serviceInstall) {
			s.opts.Locator.ServiceAccount = "no-such-account"
		}, securedir.ErrUntrustedOwner},
		"another owner of everything": {func(t *testing.T, s *serviceInstall) {
			s.hand(t, s.uid-1)
		}, securedir.ErrUntrustedOwner},
		"another owner of the file": {func(t *testing.T, s *serviceInstall) {
			must(t, os.Chown(s.file(), s.uid-1, s.gid))
		}, securedir.ErrUntrustedOwner},
		"a directory from the environment": {func(_ *testing.T, s *serviceInstall) {
			s.opts.Locator.EnvVar = "SEED_CERTS"
			s.opts.Locator.Getenv = func(string) string { return s.certs }
		}, securedir.ErrUntrustedOwner},
		"a group-writable directory": {func(t *testing.T, s *serviceInstall) {
			setMode(t, s.certs, 0o770)
		}, securedir.ErrUnsafeAccess},
		"a group-writable parent": {func(t *testing.T, s *serviceInstall) {
			setMode(t, filepath.Dir(s.certs), 0o770)
		}, securedir.ErrUnsafeAccess},
		"a group-writable file": {func(t *testing.T, s *serviceInstall) {
			setMode(t, s.file(), 0o660)
		}, securedir.ErrUnsafeAccess},
		"a link at the file": {func(t *testing.T, s *serviceInstall) {
			target := filepath.Join(s.certs, "real.crt")
			must(t, os.Rename(s.file(), target))
			must(t, os.Symlink(target, s.file()))
			must(t, os.Lchown(s.file(), s.uid, s.gid))
		}, securedir.ErrReparsePoint},
		"a link at the directory": {func(t *testing.T, s *serviceInstall) {
			target := filepath.Join(filepath.Dir(s.certs), "real")
			must(t, os.Rename(s.certs, target))
			must(t, os.Symlink(target, s.certs))
			must(t, os.Lchown(s.certs, s.uid, s.gid))
		}, securedir.ErrReparsePoint},
		"a second name for the file": {func(t *testing.T, s *serviceInstall) {
			must(t, os.Link(s.file(), filepath.Join(s.certs, "other")))
		}, securedir.ErrUnsafeAccess},
		"a pipe": {func(t *testing.T, s *serviceInstall) {
			must(t, os.Remove(s.file()))
			must(t, syscall.Mkfifo(s.file(), 0o600))
			must(t, os.Chown(s.file(), s.uid, s.gid))
		}, securedir.ErrUnsafeAccess},
		"another site's name": {func(t *testing.T, s *serviceInstall) {
			writeCertNaming(t, s.certs, fixedNow.Add(time.Hour), "localhost", "seed.local", "bank.example")
		}, httpserver.ErrNotTrustable},
		"a wildcard": {func(t *testing.T, s *serviceInstall) {
			writeCertNaming(t, s.certs, fixedNow.Add(time.Hour), "localhost", "*.local")
		}, httpserver.ErrNotTrustable},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := newServiceInstall(t)
			writeServerCert(t, s.certs, fixedNow.Add(time.Hour))
			s.hand(t, s.uid)
			tt.change(t, &s)
			fb := &fakeBackend{}
			err := installCA(t.Context(), &bytes.Buffer{}, s.opts, fb.backend(), func() time.Time { return fixedNow })
			if !errors.Is(err, tt.want) || len(fb.installed) != 0 {
				t.Fatalf("err = %v, trusted %q; want %v and nothing trusted", err, fb.installed, tt.want)
			}
		})
	}
}
