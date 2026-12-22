// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// certsDirName is the directory a product keeps its self-signed pair in when
// nothing says otherwise, relative to the working directory.
const certsDirName = "certs"

// Source names which rule of a [Locator] chose a [Location].
type Source string

// The rules, in precedence order. [SourceFirstRun] is the fallback when no
// certificate exists anywhere.
const (
	SourceCertFlag   Source = "the --cert flag"
	SourceDirFlag    Source = "the certificate directory flag"
	SourceEnv        Source = "the environment"
	SourceInstalled  Source = "the installed service"
	SourceWorkingDir Source = "the working directory"
	SourceFirstRun   Source = "the first-run default"
)

// Locator decides where a product's certificate lives. The daemon calls
// [Locator.Resolve] to choose its certificate directory and the CLI's
// install-ca calls [Locator.Find] for the file to trust; both read the same
// Locator, so they cannot name different files.
//
// Precedence, first match wins:
//
//  1. CertFile, then Dir, then the directory named by EnvVar. An explicit
//     choice is authoritative: if its certificate is missing the result says
//     so rather than quietly using another copy.
//  2. Each of Candidates, in order, that holds a certificate.
//  3. Daemon only ([Locator.Resolve]): "certs" under the working directory,
//     if it holds one.
//
// With no certificate anywhere, the daemon creates its pair in FirstRun, or
// under the working directory when FirstRun is empty. A daemon owns its
// working directory, so that is safe for it.
//
// The CLI ([Locator.Find]) never looks in the working directory. install-ca
// runs as root and turns the file it finds into a trusted root CA, so a
// "certs/server.crt" planted in whatever directory root happens to be in must
// not be reachable. Find also refuses a certificate it merely discovered (via
// EnvVar, Candidates or FirstRun) unless it and its directories pass
// [securedir.OpenFile]: owned by root, the effective user or, in an installed
// location, ServiceAccount; not links; not writable by anyone else. It returns
// the bytes it judged ([Location.Cert]), so nothing reads the path again. An
// operator who names a file with --cert has chosen it and is not
// second-guessed.
//
// All the policy is input: roots knows the mechanism and the file name
// ([DefaultCertFileName]), not which environment variable, install
// directories or default a given product uses.
type Locator struct {
	// CertFile is an explicit certificate file (install-ca --cert). The
	// daemon leaves it empty.
	CertFile string

	// Dir is an explicit certificate directory (the daemon's --cert-dir).
	Dir string

	// EnvVar names the environment variable that holds a certificate
	// directory. Empty means the product has none.
	EnvVar string

	// Candidates are the product's installed-service certificate
	// directories, most specific first. [ServiceCertDirs] builds the
	// per-OS convention; a product with a different layout lists its own.
	Candidates []string

	// FirstRun is where the daemon generates its pair when no certificate
	// exists. Empty means "certs" under the working directory. A product
	// whose service has no useful working directory (a Windows service starts
	// in System32) names its service directory here.
	FirstRun string

	// ServiceAccount is the account the Linux package runs the service as, which
	// owns the directory it generates its certificate in (seed's
	// /var/lib/seed). [Locator.Find] accepts files that account owns in
	// Candidates and FirstRun, and nowhere else. That gives the service a say
	// in what install-ca trusts, so a caller that makes the certificate a root
	// must pass it through [CheckTrustAnchor], which limits it to this host's
	// own names. Empty, or an account this host does not have, accepts root and
	// the effective user alone. Unused on macOS and Windows, where the services
	// run as root and LocalSystem.
	ServiceAccount string

	// Getenv reads the environment; nil means [os.Getenv]. Tests set it.
	Getenv func(string) string
}

// Location is where a [Locator] found, or would create, the certificate.
type Location struct {
	// Dir is the certificate directory, absolute. The daemon passes it as
	// [Config.CertDir].
	Dir string

	// CertPath is the certificate file, absolute.
	CertPath string

	// Found reports whether CertPath exists. False is normal on the
	// daemon's first run, which creates the pair in Dir.
	Found bool

	// Source is the rule that chose Dir.
	Source Source

	// Cert is the content of CertPath, when [Locator.Find] discovered it: the
	// bytes read through the handle whose owner and permissions it judged. Use
	// them, never CertPath again. Nil for a file the operator named, which is
	// not judged.
	Cert []byte

	// Tried lists every certificate path examined, in order.
	Tried []string

	// err is the first stat failure other than "does not exist", such as a
	// permission error on a parent directory.
	err error
}

// NotFoundError reports that no certificate exists at any location a
// [Locator] checks.
type NotFoundError struct {
	// Tried lists every certificate path examined, in order.
	Tried []string
}

func (e *NotFoundError) Error() string {
	var b strings.Builder
	b.WriteString("no certificate found; looked at:")
	if len(e.Tried) == 0 {
		b.WriteString("\n  (no installed location is configured for this product)")
	}
	for _, p := range e.Tried {
		b.WriteString("\n  " + p)
	}
	b.WriteString("\nStart the service once so it generates one, or pass --cert with the file's path.")
	return b.String()
}

// UntrustedError reports a discovered certificate whose directory is not safe
// to trust as a root CA (see [Locator]).
type UntrustedError struct {
	// Path is the certificate that was refused.
	Path string
	// Err is the reason, from [securedir.OpenFile].
	Err error
}

func (e *UntrustedError) Error() string {
	return fmt.Sprintf("refusing to trust %s: %v", e.Path, e.Err)
}

// Unwrap returns the reason.
func (e *UntrustedError) Unwrap() error { return e.Err }

// maxCertBytes bounds what is read as a certificate; a generated one is well
// under 4 KiB.
const maxCertBytes = 1 << 20

// readVerified checks that dir and its ancestors are private and that the
// certificate in it is a plain file with a trusted owner, and returns what the
// handle it judged reads. Tests replace it: whether a temp directory counts as
// trusted depends on the runner's accounts.
//
// The directory's other contents are not walked. The private key beside the
// certificate is written for the service account alone
// (Options.ExcludeAdministrators), so an elevated administrator running
// install-ca on Windows cannot open it to judge it, and a walk that must open
// every entry refused every installed service's directory. Only the
// certificate is trusted here, so only the certificate is judged.
var readVerified = func(dir string, opts securedir.Options) ([]byte, error) {
	// Canonical resolves links that root owns (macOS /var) and refuses one an
	// unprivileged user planted; OpenFile refuses a link at the file.
	canonical, err := securedir.Canonical(dir, opts)
	if err != nil {
		return nil, err
	}
	file, err := securedir.OpenFile(filepath.Join(canonical, DefaultCertFileName), os.O_RDONLY, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxCertBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCertBytes {
		return nil, fmt.Errorf("%s is larger than a certificate", file.Name())
	}
	return data, nil
}

// trust is who may own a certificate source found, beside root and the
// effective user. The account is looked up by name: taking the UID from the
// directory's own owner would trust whoever that is.
func (l Locator) trust(source Source) securedir.Options {
	if runtime.GOOS != "linux" || l.ServiceAccount == "" || source == SourceEnv {
		return securedir.Options{}
	}
	account, err := user.Lookup(l.ServiceAccount)
	if err != nil {
		return securedir.Options{}
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil {
		return securedir.Options{}
	}
	return securedir.Options{ExtraTrustedUIDs: []int{uid}}
}

// Resolve returns the certificate directory and file for the daemon. It never
// fails: when nothing exists, Found is false and Dir is where the daemon
// should create the pair. It may fall back to the working directory; use
// [Locator.Find] for anything that trusts the certificate.
func (l Locator) Resolve() Location { return l.resolve(true) }

func (l Locator) resolve(allowWorkingDir bool) Location {
	getenv := l.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}

	if l.CertFile != "" {
		return explicitFile(l.CertFile)
	}
	if l.Dir != "" {
		return explicitDir(l.Dir, SourceDirFlag)
	}
	if l.EnvVar != "" {
		if dir := getenv(l.EnvVar); dir != "" {
			return explicitDir(dir, SourceEnv)
		}
	}

	loc := Location{}
	for _, dir := range l.Candidates {
		if dir == "" {
			continue
		}
		if loc.check(dir, SourceInstalled) {
			return loc
		}
	}
	if !allowWorkingDir {
		if l.FirstRun != "" {
			loc.check(l.FirstRun, SourceFirstRun)
		}
		return loc
	}
	if loc.check(certsDirName, SourceWorkingDir) {
		return loc
	}

	fallback := l.FirstRun
	source := SourceFirstRun
	if fallback == "" {
		fallback, source = certsDirName, SourceWorkingDir
	}
	dir := absPath(fallback)
	loc.Dir, loc.CertPath, loc.Source = dir, filepath.Join(dir, DefaultCertFileName), source
	return loc
}

// Find returns the certificate to trust, or an error naming every path tried.
// The CLI calls it; the daemon calls [Locator.Resolve]. Unlike Resolve it
// never uses the working directory, and it refuses a discovered certificate
// whose directory is not private (an [*UntrustedError]).
func (l Locator) Find() (Location, error) {
	loc := l.resolve(false)
	if !loc.Found {
		if loc.err != nil {
			return loc, loc.err
		}
		return loc, &NotFoundError{Tried: loc.Tried}
	}
	if loc.Source == SourceEnv || loc.Source == SourceInstalled || loc.Source == SourceFirstRun {
		data, err := readVerified(loc.Dir, l.trust(loc.Source))
		if err != nil {
			return loc, &UntrustedError{Path: loc.CertPath, Err: err}
		}
		loc.Cert = data
	}
	return loc, nil
}

func explicitFile(file string) Location {
	abs := absPath(file)
	loc := Location{Source: SourceCertFlag, Dir: filepath.Dir(abs), Tried: []string{abs}}
	loc.CertPath = abs
	loc.Found, loc.err = statFile(abs)
	return loc
}

func explicitDir(dir string, source Source) Location {
	loc := Location{}
	loc.check(dir, source)
	return loc
}

// check records dir as a location and reports whether it holds a certificate.
// It always leaves loc pointing at dir, so a caller that gives up on the
// whole list is left with the last one examined; Resolve overwrites that with
// the first-run default.
func (loc *Location) check(dir string, source Source) bool {
	abs := absPath(dir)
	path := filepath.Join(abs, DefaultCertFileName)
	loc.Dir, loc.CertPath, loc.Source = abs, path, source
	loc.Tried = append(loc.Tried, path)
	found, err := statFile(path)
	if err != nil && loc.err == nil {
		loc.err = err
	}
	loc.Found = found
	return found
}

// statFile reports whether path is an existing regular file. A path that does
// not exist is not an error; anything else (permission denied on a parent) is,
// so the operator sees the real cause instead of "not found".
func statFile(path string) (bool, error) {
	info, err := os.Stat(path)
	switch {
	case err == nil:
		return !info.IsDir(), nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("cannot read %s: %w", path, err)
	}
}

// absPath makes p absolute against the working directory. If the working
// directory is gone, the relative path is returned as it is and the stat
// that follows reports the failure.
func absPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return abs
}
