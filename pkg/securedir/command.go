// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"os/user"
	"runtime"
	"strings"
)

// ReadCommand is the command an administrator runs on this host to print a
// file inside a private directory this process owns: `sudo cat` when the
// process runs as root, `sudo -u <account> cat` when it runs as a service
// account, and an administrator PowerShell `Get-Content` on Windows (the
// directory grants BUILTIN\Administrators). Products show it next to a
// setup code or recovery token so nobody has to work out how to reach a file
// only the daemon's account can read.
func ReadCommand(path string) string { return processCommands().read(path) }

// CreateCommand is the command an administrator runs on this host to create
// an empty file inside a private directory this process owns, owned by an
// account the directory trusts (a recovery trigger, for example).
func CreateCommand(path string) string { return processCommands().create(path) }

// Shell is where a [HostStep]'s command runs, so a page can say "in a
// terminal" or "in PowerShell run as administrator" without guessing the
// daemon's platform.
type Shell string

const (
	// ShellPOSIX is a terminal on macOS or Linux; the command carries its own
	// sudo.
	ShellPOSIX Shell = "posix"
	// ShellPowerShellAdmin is PowerShell run as administrator on Windows.
	ShellPowerShellAdmin Shell = "powershell-admin"
)

// HostStep is a step only an administrator on the daemon's host can take,
// the security boundary a setup or recovery page cannot replace: the file,
// the exact command for this host, and where to run it. The page shows all
// three; the copy around them stays in the product. One value carries both,
// so a page can never show a path without its command.
type HostStep struct {
	File    string `json:"file"`
	Command string `json:"command"`
	Shell   Shell  `json:"shell"`
}

// ReadStep is the step that prints path, such as the 0600 setup code or a
// recovery token ([ReadCommand]).
func ReadStep(path string) HostStep { return processCommands().readStep(path) }

// CreateStep is the step that creates path, such as the recovery trigger
// file ([CreateCommand]).
func CreateStep(path string) HostStep { return processCommands().createStep(path) }

// entryError is [Verify]'s refusal of one file or directory for who owns it or
// who can change it.
type entryError struct {
	path string
	err  error
}

func (e *entryError) Error() string { return e.path + ": " + e.err.Error() }
func (e *entryError) Unwrap() error { return e.err }

// RepairStep is the step that makes [Verify] accept the file or directory it
// refused with err on Windows: Administrators own it, or it has its directory's
// access again. ok is false for anything else, such as a link, which no command
// makes safe. The step trusts what is in the file, so it is for one that the
// administrator knows to belong there. Verify stops at the first entry it
// refuses, so another can follow.
func RepairStep(err error) (step HostStep, ok bool) {
	entry, ok := errors.AsType[*entryError](err)
	if !ok {
		return HostStep{}, false
	}
	step = HostStep{File: entry.path, Shell: ShellPowerShellAdmin}
	switch path := powershellQuote(entry.path); {
	case errors.Is(entry.err, ErrUntrustedOwner):
		step.Command = "takeown /A /F " + path
	case errors.Is(entry.err, ErrUnsafeAccess):
		step.Command = "icacls " + path + " /reset"
	default:
		return HostStep{}, false
	}
	return step, true
}

func (c hostCommands) readStep(path string) HostStep {
	return HostStep{File: path, Command: c.read(path), Shell: c.shell()}
}

func (c hostCommands) createStep(path string) HostStep {
	return HostStep{File: path, Command: c.create(path), Shell: c.shell()}
}

func (c hostCommands) shell() Shell {
	if c.goos == "windows" {
		return ShellPowerShellAdmin
	}
	return ShellPOSIX
}

type hostCommands struct {
	goos string
	// account is the process's user name; empty means root.
	account string
}

func processCommands() hostCommands {
	c := hostCommands{goos: runtime.GOOS}
	if u, err := user.Current(); err == nil && u.Uid != "0" {
		c.account = u.Username
	}
	return c
}

func (c hostCommands) read(path string) string {
	if c.goos == "windows" {
		return "Get-Content -LiteralPath " + powershellQuote(path)
	}
	return c.sudo() + "cat " + shellQuote(path)
}

func (c hostCommands) create(path string) string {
	if c.goos == "windows" {
		return "New-Item -ItemType File -Path " + powershellQuote(path)
	}
	return c.sudo() + "touch " + shellQuote(path)
}

func (c hostCommands) sudo() string {
	if c.account == "" {
		return "sudo "
	}
	return "sudo -u " + shellQuote(c.account) + " "
}

// shellQuote quotes s for a POSIX shell only when it needs it, so an ordinary
// path reads as an operator would type it.
func shellQuote(s string) string {
	plain := s != "" && strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("/._-+:@", r)
	}) < 0
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func powershellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
