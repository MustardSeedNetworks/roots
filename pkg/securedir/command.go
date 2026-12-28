// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"fmt"
	"os/user"
	"runtime"
	"strings"

	"github.com/MustardSeedNetworks/roots/internal/shellquote"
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
	// administrators, set for what is in a private directory, reports whether
	// everybody else who owns it or can change it is an administrator of this
	// computer. Verify leaves the question to RepairAdvice: a domain can be slow
	// to answer it, and a service that starts must not wait.
	administrators func() bool
}

func (e *entryError) Error() string { return e.path + ": " + e.err.Error() }
func (e *entryError) Unwrap() error { return e.err }

// linkError is [Canonical]'s refusal of a link on Windows for who owns it or who can
// change it.
type linkError struct {
	path string
	err  error
}

func (e *linkError) Error() string {
	return fmt.Sprintf("%v: %s is a link that trusted principals do not exclusively control: %v", ErrReparsePoint, e.path, e.err)
}
func (e *linkError) Unwrap() []error { return []error{ErrReparsePoint, e.err} }

// RepairAdvice says what an administrator does about the file, directory or link
// that [Verify], [RestoreAccess] or [Canonical] refused with err on Windows.
//
// It gives a command for something in the private directory when everybody else who
// owns it or can change it is an administrator of this computer. In every other
// case somebody may have planted it, and it says to inspect it. That is always so
// for the private directory itself. A name with unusual characters gets words in
// place of the command.
//
// For a link that others than administrators own or can change it gives the commands
// that make it the administrators' alone, for whoever made the link to run. They do not
// help with a link inside a directory that is verified as a whole: Verify refuses every
// link there.
//
// It is empty for any other refusal, such as a link inside the private directory.
// Verify stops at the first entry it refuses, so another can follow. An err that joins
// several refusals gets the advice for each. Asking who is an administrator can take a
// few seconds.
func RepairAdvice(err error) string {
	var advice []string
	for _, entry := range refusals(err) {
		advice = append(advice, entry.advice())
	}
	return strings.Join(advice, "\n")
}

type joinedError interface {
	error
	Unwrap() []error
}

// refusal is an error that has advice.
type refusal interface {
	error
	advice() string
}

func refusals(err error) []refusal {
	if joined, ok := errors.AsType[joinedError](err); ok {
		var all []refusal
		for _, one := range joined.Unwrap() {
			all = append(all, refusals(one)...)
		}
		if len(all) > 0 {
			return all
		}
	}
	if one, ok := errors.AsType[refusal](err); ok {
		return []refusal{one}
	}
	return nil
}

func (e *entryError) advice() string {
	if e.administrators == nil || !e.administrators() {
		return "Somebody else may have put " + printable(e.path) + " there or changed it. " +
			"Inspect it. If you did not put it there, move it away; if you need what it holds, restore it from a backup."
	}
	path := powershellQuote(e.path)
	command, words := "icacls "+path+" /reset /L",
		"remove the access entries of its own, so that it only inherits its folder's"
	if errors.Is(e.err, ErrUntrustedOwner) {
		command, words = "takeown /A /F "+path, "make the Administrators group its owner"
	}
	if !plainPath(e.path) {
		return "The name of " + printable(e.path) + " has unusual characters, so there is no command to copy. " +
			"In its Properties, under Security and Advanced, " + words + ", then try again."
	}
	return "To repair it, run this in PowerShell as administrator, then try again: " + command
}

func (e *linkError) advice() string {
	if !plainPath(e.path) {
		return "The name of the link " + printable(e.path) + " has unusual characters, so there are no commands to copy. " +
			"Remove the link, put the folder itself in its place, then try again."
	}
	quoted := powershellQuote(e.path)
	return "If you did not make the link " + e.path + ", remove it with this in PowerShell as administrator, " +
		"and do not run the commands below it:\n" +
		removeLinkCommand(quoted) + "\n" +
		"If you made it, run this there instead:\n" +
		linkCommands(quoted) + "\n" +
		"The last line shows where the link leads now. If that is the folder you chose, try again. If it is not, remove the link."
}

// removeLinkCommand takes the link at the quoted path and nothing behind it.
// Remove-Item -Recurse can empty the folder there, and cmd's rmdir would run what
// follows an & in the path.
func removeLinkCommand(quoted string) string { return "[IO.Directory]::Delete(" + quoted + ")" }

// linkCommands leave the link at the quoted path to the Administrators group and the
// system, which is enough for a service that runs as LocalSystem, as all of ours do.
// Its entries are reset first: /grant:r leaves those of other accounts. The last one
// shows where the link leads, once nobody else can turn it any more: until then another
// account could have.
func linkCommands(quoted string) string {
	return "icacls " + quoted + " /setowner '*S-1-5-32-544' /L\n" +
		"icacls " + quoted + " /reset /L\n" +
		"icacls " + quoted + " /inheritance:r /grant:r '*S-1-5-32-544:F' '*S-1-5-18:F' /L\n" +
		"(Get-Item -LiteralPath " + quoted + " -Force).Target"
}

// plainPath reports a Windows path that reads as what it is and means nothing
// to a shell.
func plainPath(path string) bool {
	return strings.IndexFunc(path, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune(` \:._-()`, r)
	}) < 0
}

// printable is s with everything but printable ASCII and line breaks written as
// <U+202E>, so that no name can change how the text around it reads. No Windows
// name holds a < or a >.
func printable(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r >= ' ' && r <= '~' {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, "<%U>", r)
		}
	}
	return b.String()
}

// printableError is err with a printable text.
type printableError struct{ err error }

func (e *printableError) Error() string { return printable(e.err.Error()) }
func (e *printableError) Unwrap() error { return e.err }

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
	return c.sudo() + "cat " + shellquote.Quote(path)
}

func (c hostCommands) create(path string) string {
	if c.goos == "windows" {
		return "New-Item -ItemType File -Path " + powershellQuote(path)
	}
	return c.sudo() + "touch " + shellquote.Quote(path)
}

func (c hostCommands) sudo() string {
	if c.account == "" {
		return "sudo "
	}
	return "sudo -u " + shellquote.Quote(c.account) + " "
}

// powershellQuote quotes s for PowerShell, which takes the typographic single
// quotes for the plain one.
func powershellQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		if strings.ContainsRune("'\u2018\u2019\u201a\u201b", r) {
			b.WriteRune(r)
		}
		b.WriteRune(r)
	}
	b.WriteByte('\'')
	return b.String()
}
