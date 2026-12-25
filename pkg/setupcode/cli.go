// SPDX-License-Identifier: BUSL-1.1

package setupcode

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/openurl"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

var (
	// ErrUsage marks a command line the setup verbs cannot run. A product
	// exits 2 on it.
	ErrUsage = errors.New("setupcode: bad command line")

	// ErrAlreadySetUp means the administrator account exists, so there is no
	// setup page to open: an upgrade or a reinstall. Installers treat it as
	// nothing to do.
	ErrAlreadySetUp = errors.New("setupcode: the administrator account already exists")

	// ErrNoFreshCode means no unexpired code was found before the wait ran
	// out: the service is not running, or its code expired before the
	// installer asked.
	ErrNoFreshCode = errors.New("setupcode: no current setup code")
)

// Exit codes of the setup verbs, the contract installers key on.
const (
	ExitOK           = 0
	ExitFailed       = 1
	ExitUsage        = 2
	ExitAlreadySetUp = 3
	ExitNoFreshCode  = 4
	ExitNoConsole    = 5
)

// ExitCode is the process exit code for an error a [CLI] verb returned.
func ExitCode(err error) int {
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, ErrUsage):
		return ExitUsage
	case errors.Is(err, ErrAlreadySetUp):
		return ExitAlreadySetUp
	case errors.Is(err, ErrNoFreshCode):
		return ExitNoFreshCode
	case errors.Is(err, openurl.ErrNoConsoleUser), errors.Is(err, openurl.ErrUnsupported):
		return ExitNoConsole
	default:
		return ExitFailed
	}
}

// CLI is the installer side of first run, the `setup link` and `setup reset`
// verbs every product ships. An installer runs them as root or LocalSystem,
// which can read the service's code file, so the operator never does. The
// product supplies its policy (where the installed service keeps its code,
// whether it is claimed, its port); CLI owns the flags, the wait and what is
// printed.
type CLI struct {
	// Program is the product's executable name; it names the verbs in usage
	// errors.
	Program string

	// Port is the product's default HTTPS port.
	Port uint16

	// Dir returns the installed service's setup-code directory, the one its
	// [Manager] was created on.
	Dir func() (string, error)

	// FileName is the code file's name in Dir; empty means [DefaultFileName].
	FileName string

	// TTL is the service's code lifetime; zero means [DefaultTTL]. A code file
	// older than TTL holds a code the service no longer accepts.
	TTL time.Duration

	// Claimed reports whether the installed service has its administrator.
	Claimed func() (bool, error)

	// Repairs restore the access of what the product's own commands wrote where
	// its service keeps it, such as [securedir.RestoreAccess] over a file and
	// [securedir.RestoreArchives]. Reset calls them all, because the service
	// refuses to start over a file a command left open to the account of whoever
	// ran it. Each returns the names it changed. On Windows Reset also writes what
	// they refuse to the Application event log: an installer started by hand keeps
	// no log and shows only that the service did not start.
	Repairs []func() (restored []string, err error)

	// Open shows the link in the console user's browser; nil means
	// [openurl.Open].
	Open func(ctx context.Context, url string) error

	now    func() time.Time
	sleep  func(context.Context, time.Duration) error
	report func(program string, cause error)
}

// pollInterval is how often Link looks for the code while it waits.
const pollInterval = 250 * time.Millisecond

// Link runs `<program> setup link`: it prints the first-run link for the
// installed service, or with --open shows it in the console user's browser
// and prints only that it did. --wait lets an installer call it right after
// starting the service, which writes its code as it starts.
//
// With --open the link itself is never printed, so an installer log never
// holds the code.
func (c CLI) Link(ctx context.Context, w io.Writer, args []string) error {
	flags := flag.NewFlagSet(c.Program+" setup link", flag.ContinueOnError)
	host := flags.String("host", "localhost", "the host name in the link")
	port := flags.Uint("port", uint(c.Port), "the HTTPS port in the link")
	wait := flags.Duration("wait", 0, "how long to wait for the service to write its code")
	openIt := flags.Bool("open", false, "open the link in the console user's browser instead of printing it")
	if help, err := parse(flags, w, args); help || err != nil {
		return err
	}
	if *port == 0 || *port > 65535 {
		return fmt.Errorf("%w: --port %d is out of range", ErrUsage, *port)
	}
	if c.Dir == nil || c.Claimed == nil {
		return errors.New("setupcode: CLI needs Dir and Claimed")
	}
	claimed, err := c.Claimed()
	if err != nil {
		return fmt.Errorf("setupcode: read the administrator account: %w", err)
	}
	if claimed {
		return ErrAlreadySetUp
	}
	dir, err := c.Dir()
	if err != nil {
		return fmt.Errorf("setupcode: find the setup code: %w", err)
	}
	path := filepath.Join(dir, cmp.Or(c.FileName, DefaultFileName))
	link, err := c.waitLink(ctx, path, *host, uint16(*port), *wait)
	if err != nil {
		return err
	}
	if !*openIt {
		return write(w, "%s\n", link)
	}
	open := c.Open
	if open == nil {
		open = openurl.Open
	}
	if err = open(ctx, link); err != nil {
		return fmt.Errorf("setupcode: open the setup page: %w", err)
	}
	return write(w, "Opened the %s setup page in the console user's browser.\n", c.Program)
}

// waitLink returns the link for the code in path once the file holds a code
// younger than the TTL, looking until wait has passed.
func (c CLI) waitLink(ctx context.Context, path, host string, port uint16, wait time.Duration) (string, error) {
	now := c.now
	if now == nil {
		now = time.Now
	}
	sleep := c.sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	ttl := cmp.Or(c.TTL, DefaultTTL)
	deadline := now().Add(wait)
	for {
		link, err := freshLink(path, host, port, now().Add(-ttl))
		if err == nil {
			return link, nil
		}
		if !errors.Is(err, ErrNoFreshCode) {
			return "", err
		}
		if !now().Before(deadline) {
			return "", fmt.Errorf("%w in %s: is the %s service running?", ErrNoFreshCode, path, c.Program)
		}
		if err = sleep(ctx, pollInterval); err != nil {
			return "", err
		}
	}
}

// freshLink is [ReadLink] for a code written after since. A missing, empty
// or older file is [ErrNoFreshCode]; anything else that stops the read is
// returned as it is.
func freshLink(path, host string, port uint16, since time.Time) (string, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNoFreshCode
	}
	if err != nil {
		return "", fmt.Errorf("setupcode: read code: %w", err)
	}
	if !fi.Mode().IsRegular() || fi.ModTime().Before(since) {
		return "", ErrNoFreshCode
	}
	link, err := ReadLink(path, host, port)
	if errors.Is(err, ErrNoLinkCode) {
		return "", ErrNoFreshCode
	}
	return link, err
}

// Reset runs `<program> setup reset`: it removes the installed service's
// setup-code directory, so the service creates it afresh, under its own
// account and with the access securedir requires, when it next starts. An
// installer runs it while the service is stopped, which repairs a directory
// an earlier manual run left with the wrong owner (FR-F6). The directory only
// ever holds the one-time code, which the service replaces when it starts.
//
// Before that it calls every one of Repairs, whether or not another fails.
func (c CLI) Reset(_ context.Context, w io.Writer, args []string) error {
	flags := flag.NewFlagSet(c.Program+" setup reset", flag.ContinueOnError)
	if help, err := parse(flags, w, args); help || err != nil {
		return err
	}
	// First, so that Dir may refuse a data directory whose files are open to
	// somebody else.
	return errors.Join(c.repair(w), c.removeCode(w))
}

func (c CLI) repair(w io.Writer) error {
	var printed, err error
	for _, repair := range c.Repairs {
		restored, refused := repair()
		err = errors.Join(err, refused)
		for _, name := range restored {
			printed = errors.Join(printed, write(w, "Restored the access of %s for the %s service.\n", name, c.Program))
		}
	}
	if err == nil {
		return printed
	}
	err = fmt.Errorf("setupcode: the %s service will not start while this stands: %w", c.Program, err)
	if advice := securedir.RepairAdvice(err); advice != "" {
		err = fmt.Errorf("%w\n%s", err, advice)
	}
	report := c.report
	if report == nil {
		report = reportEvent
	}
	report(c.Program, err)
	return errors.Join(printed, err)
}

func (c CLI) removeCode(w io.Writer) error {
	if c.Dir == nil {
		return errors.New("setupcode: CLI needs Dir")
	}
	dir, err := c.Dir()
	if err != nil {
		return fmt.Errorf("setupcode: find the setup code directory: %w", err)
	}
	if _, err = os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err = removeOwn(dir); err != nil {
		return fmt.Errorf("setupcode: remove %s: %w", dir, err)
	}
	return write(w, "Removed %s; the %s service recreates it when it starts.\n", dir, c.Program)
}

// parse parses args into flags. -h or --help prints the flags to w and
// reports help, which ends the verb with nothing done.
func parse(flags *flag.FlagSet, w io.Writer, args []string) (help bool, err error) {
	// flag would print its own error and the usage to stderr; the error is
	// returned instead, and the usage is printed only when asked for.
	flags.SetOutput(io.Discard)
	if err = flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(w)
			flags.PrintDefaults()
			return true, nil
		}
		return false, fmt.Errorf("%w: %w", ErrUsage, err)
	}
	if flags.NArg() != 0 {
		return false, fmt.Errorf("%w: unexpected argument %q", ErrUsage, strings.Join(flags.Args(), " "))
	}
	return false, nil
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

func write(w io.Writer, format string, args ...any) error {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return fmt.Errorf("setupcode: write output: %w", err)
	}
	return nil
}
