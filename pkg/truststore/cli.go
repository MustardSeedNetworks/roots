// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// ErrUsage marks a command line install-ca cannot run: an unknown flag, a
// stray argument, or two actions at once. A product exits 2 on it.
var ErrUsage = errors.New("bad command line")

// CLI is the install-ca subcommand every product ships. The product supplies
// its policy (name, help text, where its certificate is); CLI owns the flags,
// the choice of action and what is written.
type CLI struct {
	// Program is the product's executable name ("seed", "trellisd"). It names
	// the command in usage errors, and in the printed administrator command
	// when the running executable's path cannot be found.
	Program string

	// Usage is the help text, printed before the flag list.
	Usage string

	// Options is the product's install-ca policy. certFile is --cert, empty
	// for the product's own certificate.
	Options func(certFile string) (CAOptions, error)

	// AdminCommand makes an unprivileged macOS or Linux run without --cert
	// print the sudo command, with the certificate's path, instead of
	// changing the trust store. It is for a product whose certificate is in
	// the operator's own data directory, which a sudo run resolves against
	// root's home. Windows elevates within the operator's profile, so it
	// acts directly.
	AdminCommand bool
}

// Flags is the parsed install-ca command line.
type Flags struct {
	Cert             string
	Uninstall        bool
	PrintFingerprint bool
	// NewCertificate discards the generated certificate, so the service makes
	// another when it next starts, and ends this host's trust in it.
	NewCertificate bool
	// Wait is how long an install waits for the service to write its
	// certificate: an installer starts the service and trusts its
	// certificate in one step.
	Wait time.Duration
}

// Register binds the install-ca flags on fs. A product
// with install-ca flags of its own registers them on the same set, parses it
// itself and calls [CLI.Exec].
func (f *Flags) Register(fs *flag.FlagSet) {
	fs.StringVar(&f.Cert, "cert", "",
		"the PEM certificate to use (default: the one the product's service generated)")
	fs.BoolVar(&f.Uninstall, "uninstall", false, "remove the certificate from the trust store")
	fs.BoolVar(&f.PrintFingerprint, "print-fingerprint", false,
		"print the certificate's SHA-256 fingerprint and change nothing")
	fs.BoolVar(&f.NewCertificate, "new-certificate", false,
		"delete the certificate the service generated, so it makes a new one when it restarts, and stop "+
			"trusting it on this computer; every computer then has to trust the new one")
	fs.DurationVar(&f.Wait, "wait", 0,
		"how long to wait for the service to write its certificate before trusting it")
}

// Run parses args and runs install-ca, writing what it did to w. -h or --help
// writes Usage and the flags to w and returns nil.
//
// A returned error is complete: the caller prints it to stderr and exits
// non-zero, 2 when it wraps [ErrUsage].
func (c CLI) Run(ctx context.Context, w io.Writer, args []string) error {
	fs := flag.NewFlagSet(c.Program+" install-ca", flag.ContinueOnError)
	// flag would print its own error and the usage to stderr; the error is
	// returned instead, and the usage is printed only when asked for.
	fs.SetOutput(io.Discard)
	var f Flags
	f.Register(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			write(w, "%s", c.Usage)
			fs.SetOutput(w)
			fs.PrintDefaults()
			return nil
		}
		return c.usageError(err.Error())
	}
	if fs.NArg() > 0 {
		return c.usageError(fmt.Sprintf("unexpected argument %q", fs.Arg(0)))
	}
	return c.Exec(ctx, w, f)
}

// Exec runs the action f names, writing what it did to w: print the
// fingerprint, print the administrator command (see [CLI.AdminCommand]),
// uninstall, or install.
func (c CLI) Exec(ctx context.Context, w io.Writer, f Flags) error {
	return c.exec(ctx, w, f, hostEnv())
}

// env is what Exec reads from the process and the host. Tests replace it: the
// real backend modifies the machine's trust store.
type env struct {
	backend    backend
	now        func() time.Time
	goos       string
	euid       int
	executable func() (string, error)
	sleep      func(context.Context, time.Duration) error
}

func hostEnv() env {
	return env{
		backend: hostBackend, now: time.Now, goos: runtime.GOOS, euid: os.Geteuid(), executable: os.Executable,
		sleep: sleepCtx,
	}
}

func (c CLI) exec(ctx context.Context, w io.Writer, f Flags, e env) error {
	actions := 0
	for _, chosen := range []bool{f.Uninstall, f.PrintFingerprint, f.NewCertificate} {
		if chosen {
			actions++
		}
	}
	if actions > 1 {
		return c.usageError("give at most one of --uninstall, --print-fingerprint and --new-certificate")
	}
	if f.NewCertificate && f.Cert != "" {
		return c.usageError("--new-certificate replaces the certificate the service generated; it does not take --cert")
	}
	opts, err := c.Options(f.Cert)
	if err != nil {
		return err
	}
	unprivileged := c.AdminCommand && e.goos != "windows" && e.euid != 0
	switch {
	case f.PrintFingerprint:
		return PrintFingerprint(w, opts)
	case f.NewCertificate:
		if unprivileged {
			if err = c.checkUntrusted(ctx, opts, e); err != nil {
				return err
			}
		}
		return newCertificate(ctx, w, opts, e.backend, e.goos)
	case unprivileged && f.Cert == "":
		return c.printAdminCommand(w, opts, f.Uninstall, e.executable)
	case f.Uninstall:
		announcePasswordWindow(w, e.goos)
		return uninstallCA(ctx, w, opts, e.backend)
	default:
		if err = waitForCert(ctx, opts, f.Wait, e); err != nil {
			return err
		}
		announcePasswordWindow(w, e.goos)
		return installCA(ctx, w, opts, e.backend, e.now)
	}
}

// announcePasswordWindow says why the command may stand still on macOS, which
// asks for an administrator's password in a window even under sudo.
func announcePasswordWindow(w io.Writer, goos string) {
	if goos == "darwin" {
		write(w, "macOS may open a window asking for an administrator's password; this command waits for it.\n")
	}
}

// certPoll is how often an install looks for the certificate while it waits.
const certPoll = 500 * time.Millisecond

// waitForCert returns once the certificate exists or wait has passed;
// whatever is then wrong with it, install reports in its own words.
func waitForCert(ctx context.Context, opts CAOptions, wait time.Duration, e env) error {
	find := func() error {
		if opts.Source != nil {
			_, _, err := opts.Source()
			return err
		}
		_, err := opts.Locator.Find()
		return err
	}
	deadline := e.now().Add(wait)
	for e.now().Before(deadline) {
		var missing *httpserver.NotFoundError
		if err := find(); !errors.As(err, &missing) {
			return nil
		}
		if err := e.sleep(ctx, certPoll); err != nil {
			return err
		}
	}
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// printAdminCommand finds the certificate as the operator and prints the one
// command an administrator runs to trust (or untrust) exactly that file.
// Loading it the way install-ca will means a missing or damaged certificate is
// reported now, in install-ca's own words, before the operator reaches for
// sudo.
func (c CLI) printAdminCommand(w io.Writer, opts CAOptions, uninstall bool, executable func() (string, error)) error {
	loc, _, err := load(opts)
	if err != nil {
		return err
	}
	write(w, "Changing the trust store needs an administrator. Run:\n  %s\n", c.adminCommand(loc, uninstall, executable))
	return nil
}

func (c CLI) adminCommand(loc httpserver.Location, uninstall bool, executable func() (string, error)) string {
	exe, err := executable()
	if err != nil {
		exe = c.Program
	}
	action := ""
	if uninstall {
		action = " --uninstall"
	}
	return fmt.Sprintf("sudo %s install-ca%s --cert %s", shellQuote(exe), action, shellQuote(loc.CertPath))
}

// checkUntrusted stops an unprivileged --new-certificate while this host trusts
// the certificate's authority or a recorded one. The administrator command that
// ends the trust reads the certificate, so it has to run before the certificate
// is deleted.
func (c CLI) checkUntrusted(ctx context.Context, opts CAOptions, e env) error {
	loc, cd, err := loadGenerated(opts)
	if err != nil {
		return err
	}
	if err = checkRecordAccess(opts); err != nil {
		return err
	}
	// newCertificate reports what is refused.
	recorded, _, _ := readRecord(opts)
	store, err := listTrusted(ctx, io.Discard, opts, e.backend)
	if errors.Is(err, ErrUnsupportedPlatform) {
		return nil
	}
	if err != nil {
		return &Error{
			What: "nothing was deleted: cannot tell whether this computer trusts the authority that signed " + loc.CertPath,
			Why:  withoutNext(err),
			Next: fmt.Sprintf("fix the cause above and run the command again, or delete %s by hand and restart %s", loc.CertPath, opts.Product),
			Err:  err,
		}
	}
	var byHand strings.Builder
	for _, old := range withCert(recorded, cd) {
		if holds(store, old) {
			byHand.WriteString(" " + removeByHand(e.goos, old.cert))
		}
	}
	if byHand.Len() == 0 {
		return nil
	}
	return &Error{
		What: "nothing was deleted: this computer still trusts the authority that signed " + loc.CertPath + ", or one before it",
		Why:  "until that ends, whoever has the old key can pose as this host here, and ending it needs an administrator",
		Next: fmt.Sprintf("run this, then the same command again:\n  %s\n"+
			"If nobody can answer the window in which macOS may ask for a password, delete %s by hand and restart %s. "+
			"This computer then trusts the old authority until someone removes it.%s",
			c.adminCommand(loc, true, e.executable), loc.CertPath, opts.Product, byHand.String()),
	}
}

func (c CLI) usageError(msg string) error {
	return fmt.Errorf("%w: %s (see `%s install-ca -h`)", ErrUsage, msg, c.Program)
}

// shellQuote single-quotes p for a POSIX shell when it holds anything but the
// characters a path normally needs ("Application Support" has a space).
func shellQuote(p string) string {
	plain := func(r rune) bool {
		return r == '/' || r == '.' || r == '-' || r == '_' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
	}
	if strings.IndexFunc(p, func(r rune) bool { return !plain(r) }) < 0 {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}
