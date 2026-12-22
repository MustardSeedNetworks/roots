// SPDX-License-Identifier: BUSL-1.1

package httpserver_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// seedCert creates <dir>/server.crt and returns the directory.
func seedCert(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, httpserver.DefaultCertFileName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func certIn(dir string) string { return filepath.Join(dir, httpserver.DefaultCertFileName) }

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLocatorResolveOrder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	flagDir := seedCert(t, filepath.Join(root, "flag"))
	envDir := seedCert(t, filepath.Join(root, "env"))
	firstInstalled := seedCert(t, filepath.Join(root, "installed-1"))
	secondInstalled := seedCert(t, filepath.Join(root, "installed-2"))
	missing := filepath.Join(root, "missing")
	env := envOf(map[string]string{"X_CERT_DIR": envDir})

	tests := []struct {
		name       string
		loc        httpserver.Locator
		wantDir    string
		wantSource httpserver.Source
	}{
		{
			name:       "cert flag beats everything",
			loc:        httpserver.Locator{CertFile: certIn(flagDir), Dir: envDir, EnvVar: "X_CERT_DIR", Candidates: []string{firstInstalled}, Getenv: env},
			wantDir:    flagDir,
			wantSource: httpserver.SourceCertFlag,
		},
		{
			name:       "dir flag beats env and candidates",
			loc:        httpserver.Locator{Dir: flagDir, EnvVar: "X_CERT_DIR", Candidates: []string{firstInstalled}, Getenv: env},
			wantDir:    flagDir,
			wantSource: httpserver.SourceDirFlag,
		},
		{
			name:       "env beats candidates",
			loc:        httpserver.Locator{EnvVar: "X_CERT_DIR", Candidates: []string{firstInstalled}, Getenv: env},
			wantDir:    envDir,
			wantSource: httpserver.SourceEnv,
		},
		{
			name:       "unset env falls through to candidates",
			loc:        httpserver.Locator{EnvVar: "UNSET", Candidates: []string{firstInstalled}, Getenv: env},
			wantDir:    firstInstalled,
			wantSource: httpserver.SourceInstalled,
		},
		{
			name:       "first candidate with a cert wins",
			loc:        httpserver.Locator{Candidates: []string{missing, secondInstalled, firstInstalled}, Getenv: env},
			wantDir:    secondInstalled,
			wantSource: httpserver.SourceInstalled,
		},
		{
			name:       "empty candidates are skipped",
			loc:        httpserver.Locator{Candidates: []string{"", firstInstalled}, Getenv: env},
			wantDir:    firstInstalled,
			wantSource: httpserver.SourceInstalled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tt.loc.Resolve()
			if !got.Found || got.Dir != tt.wantDir || got.CertPath != certIn(tt.wantDir) || got.Source != tt.wantSource {
				t.Errorf("Resolve() = %+v, want dir %q source %q found", got, tt.wantDir, tt.wantSource)
			}
		})
	}
}

// An explicit choice never falls through to another copy: a typo in --cert-dir
// must not silently trust a different certificate.
func TestLocatorExplicitIsAuthoritative(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	installed := seedCert(t, filepath.Join(root, "installed"))
	absent := filepath.Join(root, "absent")
	env := envOf(map[string]string{"X_CERT_DIR": absent})

	tests := []struct {
		name string
		loc  httpserver.Locator
		want []string
	}{
		{"cert flag", httpserver.Locator{CertFile: certIn(absent), Candidates: []string{installed}}, []string{certIn(absent)}},
		{"dir flag", httpserver.Locator{Dir: absent, Candidates: []string{installed}}, []string{certIn(absent)}},
		{"env", httpserver.Locator{EnvVar: "X_CERT_DIR", Candidates: []string{installed}, Getenv: env}, []string{certIn(absent)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.loc.Find()
			var nf *httpserver.NotFoundError
			if !errors.As(err, &nf) {
				t.Fatalf("Find() error = %v, want *NotFoundError", err)
			}
			if got.Found || !slices.Equal(nf.Tried, tt.want) {
				t.Errorf("Found=%v Tried=%q, want not found, %q", got.Found, nf.Tried, tt.want)
			}
		})
	}
}

func TestLocatorAllMissingNamesEveryPath(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	loc := httpserver.Locator{Candidates: []string{a, b}, Getenv: envOf(nil)}

	_, err := loc.Find()
	var nf *httpserver.NotFoundError
	if !errors.As(err, &nf) {
		t.Fatalf("Find() error = %v, want *NotFoundError", err)
	}
	want := []string{certIn(a), certIn(b)}
	if !slices.Equal(nf.Tried, want) {
		t.Fatalf("Tried = %q, want %q", nf.Tried, want)
	}
	for _, p := range nf.Tried {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("error does not name %s:\n%s", p, err)
		}
	}
	if !strings.Contains(err.Error(), "--cert") {
		t.Errorf("error has no next step:\n%s", err)
	}
}

func TestLocatorRelativeWorkingDirFallback(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	seedCert(t, filepath.Join(root, "certs"))

	got := httpserver.Locator{Getenv: envOf(nil)}.Resolve()
	if !got.Found || got.Source != httpserver.SourceWorkingDir {
		t.Fatalf("Resolve() = %+v, want found via the working directory", got)
	}
	if !filepath.IsAbs(got.Dir) || !filepath.IsAbs(got.CertPath) {
		t.Errorf("paths must be absolute: %+v", got)
	}
	if evalDir(t, got.Dir) != evalDir(t, filepath.Join(root, "certs")) {
		t.Errorf("Dir = %q, want %q", got.Dir, filepath.Join(root, "certs"))
	}
}

func TestLocatorRelativeFlagsAreMadeAbsolute(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	seedCert(t, filepath.Join(root, "rel"))

	for name, loc := range map[string]httpserver.Locator{
		"cert flag": {CertFile: filepath.Join("rel", httpserver.DefaultCertFileName)},
		"dir flag":  {Dir: "rel"},
	} {
		got := loc.Resolve()
		if !got.Found || !filepath.IsAbs(got.CertPath) || !filepath.IsAbs(got.Dir) {
			t.Errorf("%s: Resolve() = %+v, want an absolute, found location", name, got)
		}
	}
}

func TestLocatorFirstRunDefault(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	service := filepath.Join(root, "service", "certs")

	tests := []struct {
		name       string
		loc        httpserver.Locator
		wantDir    string
		wantSource httpserver.Source
	}{
		{"named first-run dir", httpserver.Locator{FirstRun: service, Getenv: envOf(nil)}, service, httpserver.SourceFirstRun},
		{"working directory by default", httpserver.Locator{Getenv: envOf(nil)}, filepath.Join(root, "certs"), httpserver.SourceWorkingDir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.loc.Resolve()
			if got.Found || got.Source != tt.wantSource || evalDir(t, got.Dir) != evalDir(t, tt.wantDir) {
				t.Errorf("Resolve() = %+v, want not found, dir %q, source %q", got, tt.wantDir, tt.wantSource)
			}
		})
	}
}

func TestLocatorDirectoryAtCertPathIsNotACertificate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(certIn(dir), 0o750); err != nil {
		t.Fatal(err)
	}
	if got := (httpserver.Locator{Dir: dir}).Resolve(); got.Found {
		t.Errorf("a directory named server.crt counted as a certificate: %+v", got)
	}
}

func TestLocatorReportsUnreadableParent(t *testing.T) {
	if os.Geteuid() == 0 || filepath.Separator == '\\' {
		t.Skip("permission bits are not enforced for root or on Windows")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	if err := os.Mkdir(locked, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })

	_, err := httpserver.Locator{Dir: filepath.Join(locked, "certs")}.Find()
	var nf *httpserver.NotFoundError
	if err == nil || errors.As(err, &nf) {
		t.Fatalf("Find() error = %v, want the permission failure, not a plain not-found", err)
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("error does not wrap the permission cause: %v", err)
	}
}

// evalDir normalizes macOS's /var -> /private/var symlink so a
// path built from t.TempDir compares equal to one derived from os.Getwd.
func evalDir(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return p
	}
	return r
}

// install-ca runs as root, so a certificate planted in the directory root
// happens to be in must never be reachable. The daemon, which owns its working
// directory, still finds it.
func TestFindNeverUsesWorkingDir(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	seedCert(t, filepath.Join(root, "certs"))
	loc := httpserver.Locator{Getenv: envOf(nil)}

	if got := loc.Resolve(); !got.Found || got.Source != httpserver.SourceWorkingDir {
		t.Fatalf("Resolve() = %+v, want the daemon to find ./certs", got)
	}
	got, err := loc.Find()
	var nf *httpserver.NotFoundError
	if !errors.As(err, &nf) || got.Found {
		t.Fatalf("Find() = %+v, %v; want *NotFoundError and not found", got, err)
	}
	if len(nf.Tried) != 0 {
		t.Errorf("Tried = %q, want none (nothing is configured)", nf.Tried)
	}
	if !strings.Contains(err.Error(), "--cert") {
		t.Errorf("error has no next step:\n%s", err)
	}
}

func TestFindVerifiesDiscoveredCertificates(t *testing.T) {
	root := t.TempDir()
	envDir := seedCert(t, filepath.Join(root, "env"))
	installed := seedCert(t, filepath.Join(root, "installed"))
	firstRun := seedCert(t, filepath.Join(root, "firstrun"))
	explicit := seedCert(t, filepath.Join(root, "explicit"))
	env := envOf(map[string]string{"X_CERT_DIR": envDir})
	denied := errors.New("writable by others")

	tests := []struct {
		name      string
		loc       httpserver.Locator
		wantDir   string
		wantCheck bool
	}{
		{"env", httpserver.Locator{EnvVar: "X_CERT_DIR", Getenv: env}, envDir, true},
		{"installed", httpserver.Locator{Candidates: []string{installed}, Getenv: env}, installed, true},
		{"first run", httpserver.Locator{FirstRun: firstRun, Getenv: envOf(nil)}, firstRun, true},
		{"cert flag is chosen, not discovered", httpserver.Locator{CertFile: certIn(explicit)}, explicit, false},
		{"dir flag is chosen, not discovered", httpserver.Locator{Dir: explicit}, explicit, false},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/trusted", func(t *testing.T) {
			var checked []string
			defer httpserver.SetReadVerified(func(dir string, _ securedir.Options) ([]byte, error) {
				checked = append(checked, dir)
				return []byte("judged"), nil
			})()
			got, err := tt.loc.Find()
			if err != nil || got.Dir != tt.wantDir {
				t.Fatalf("Find() = %+v, %v", got, err)
			}
			if (len(checked) == 1 && checked[0] == tt.wantDir) != tt.wantCheck || (len(checked) != 0) != tt.wantCheck {
				t.Errorf("verify calls = %q, want check=%v of %s", checked, tt.wantCheck, tt.wantDir)
			}
			if (string(got.Cert) == "judged") != tt.wantCheck {
				t.Errorf("Cert = %q, want the judged bytes: %v", got.Cert, tt.wantCheck)
			}
		})
		t.Run(tt.name+"/untrusted", func(t *testing.T) {
			defer httpserver.SetReadVerified(func(string, securedir.Options) ([]byte, error) { return nil, denied })()
			_, err := tt.loc.Find()
			var ue *httpserver.UntrustedError
			if tt.wantCheck {
				if !errors.As(err, &ue) || !errors.Is(err, denied) || ue.Path != certIn(tt.wantDir) {
					t.Errorf("Find() error = %v, want *UntrustedError naming %s", err, certIn(tt.wantDir))
				}
			} else if err != nil {
				t.Errorf("an explicit choice was second-guessed: %v", err)
			}
		})
	}
}

// worldWritable is the mode a hostile or careless install leaves behind.
const worldWritable os.FileMode = 0o777

func TestFindRealVerification(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("unix permission bits; Windows ACL checks are covered in pkg/securedir")
	}
	root := t.TempDir()
	dir := seedCert(t, filepath.Join(root, "certs"))
	loc := httpserver.Locator{Candidates: []string{dir}}

	if _, err := loc.Find(); err != nil {
		t.Fatalf("a private directory was refused: %v", err)
	}
	parent, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = parent.Close() }()
	if chmodErr := parent.Chmod("certs", worldWritable); chmodErr != nil {
		t.Fatal(chmodErr)
	}
	_, err = loc.Find()
	var ue *httpserver.UntrustedError
	if !errors.As(err, &ue) {
		t.Fatalf("a world-writable directory was trusted: %v", err)
	}
}
