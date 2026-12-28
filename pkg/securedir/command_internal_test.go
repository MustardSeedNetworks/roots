// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestHostCommands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		cmds       hostCommands
		path       string
		wantRead   string
		wantCreate string
	}{
		{
			"root daemon",
			hostCommands{goos: "darwin"},
			"/usr/local/niac/.niac/auth-setup/setup-code",
			"sudo cat /usr/local/niac/.niac/auth-setup/setup-code",
			"sudo touch /usr/local/niac/.niac/auth-setup/setup-code",
		},
		{
			"service account",
			hostCommands{goos: "linux", account: "niac"},
			"/var/lib/niac/.niac/auth-recovery/recover",
			"sudo -u niac cat /var/lib/niac/.niac/auth-recovery/recover",
			"sudo -u niac touch /var/lib/niac/.niac/auth-recovery/recover",
		},
		{
			"space and quote are quoted",
			hostCommands{goos: "linux"},
			"/srv/my data/o'k",
			`sudo cat '/srv/my data/o'\''k'`,
			`sudo touch '/srv/my data/o'\''k'`,
		},
		{
			"windows",
			hostCommands{goos: "windows", account: `NT AUTHORITY\SYSTEM`},
			`C:\ProgramData\NiAC\auth-setup\it's`,
			`Get-Content -LiteralPath 'C:\ProgramData\NiAC\auth-setup\it''s'`,
			`New-Item -ItemType File -Path 'C:\ProgramData\NiAC\auth-setup\it''s'`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.cmds.read(tt.path); got != tt.wantRead {
				t.Errorf("read = %q, want %q", got, tt.wantRead)
			}
			if got := tt.cmds.create(tt.path); got != tt.wantCreate {
				t.Errorf("create = %q, want %q", got, tt.wantCreate)
			}
		})
	}
}

func TestHostSteps(t *testing.T) {
	t.Parallel()
	unix := hostCommands{goos: "linux", account: "seed"}
	windows := hostCommands{goos: "windows"}
	for _, tc := range []struct {
		name string
		got  HostStep
		want HostStep
	}{
		{"read on unix", unix.readStep("/var/lib/seed/code"), HostStep{"/var/lib/seed/code", "sudo -u seed cat /var/lib/seed/code", ShellPOSIX}},
		{"create on unix", unix.createStep("/var/lib/seed/recover"), HostStep{"/var/lib/seed/recover", "sudo -u seed touch /var/lib/seed/recover", ShellPOSIX}},
		{"read on windows", windows.readStep(`C:\ProgramData\Seed\code`), HostStep{`C:\ProgramData\Seed\code`, `Get-Content -LiteralPath 'C:\ProgramData\Seed\code'`, ShellPowerShellAdmin}},
		{"create on windows", windows.createStep(`C:\ProgramData\Seed\recover`), HostStep{`C:\ProgramData\Seed\recover`, `New-Item -ItemType File -Path 'C:\ProgramData\Seed\recover'`, ShellPowerShellAdmin}},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, tc.got, tc.want)
		}
	}
	if step := ReadStep("/x"); step.File != "/x" || step.Command != ReadCommand("/x") {
		t.Errorf("ReadStep = %+v", step)
	}
	if step := CreateStep("/x"); step.File != "/x" || step.Command != CreateCommand("/x") {
		t.Errorf("CreateStep = %+v", step)
	}
}

func TestHostStepJSON(t *testing.T) {
	t.Parallel()
	got, err := json.Marshal(hostCommands{goos: "darwin"}.readStep("/usr/local/niac/code"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"file":"/usr/local/niac/code","command":"sudo cat /usr/local/niac/code","shell":"posix"}`; string(got) != want {
		t.Fatalf("JSON = %s, want %s", got, want)
	}
}

func TestRepairAdvice(t *testing.T) {
	t.Parallel()
	const file = `C:\ProgramData\Widget (1)\a_b-1.db`
	const inspect = "if you need what it holds, restore it from a backup."
	yes, no := func() bool { return true }, func() bool { return false }
	for name, tt := range map[string]struct {
		cause          error
		administrators func() bool
		want           string // the end of the advice
	}{
		"an administrator's access":   {ErrUnsafeAccess, yes, `try again: icacls '` + file + `' /reset /L`},
		"an administrator's file":     {ErrUntrustedOwner, yes, `try again: takeown /A /F '` + file + `'`},
		"another's access":            {ErrUnsafeAccess, no, inspect},
		"another's file":              {ErrUntrustedOwner, no, inspect},
		"access to the directory":     {ErrUnsafeAccess, nil, inspect},
		"the directory's other owner": {ErrUntrustedOwner, nil, inspect},
	} {
		refusal := &entryError{path: file, err: tt.cause, administrators: tt.administrators}
		if got := RepairAdvice(&printableError{fmt.Errorf("verify: %w", refusal)}); !strings.HasSuffix(got, tt.want) {
			t.Errorf("%s: RepairAdvice = %q; want it to end in %q", name, got, tt.want)
		}
	}
	if got := RepairAdvice(fmt.Errorf("%w: %s", ErrReparsePoint, file)); got != "" {
		t.Errorf("a link has the advice %q", got)
	}
}

func TestRepairAdviceForALink(t *testing.T) {
	t.Parallel()
	const link = `C:\ProgramData\Widget (1)`
	refused := fmt.Errorf("the data directory: %w", &linkError{link, ErrUnsafeAccess})
	if !errors.Is(refused, ErrReparsePoint) || !errors.Is(refused, ErrUnsafeAccess) {
		t.Errorf("%v is not the refusal of a link for who can change it", refused)
	}
	got := RepairAdvice(refused)
	if !strings.Contains(got, "If you did not make the link "+link+", remove it") ||
		!strings.Contains(got, "\n"+removeLinkCommand("'"+link+"'")+"\n") ||
		!strings.Contains(got, "\n"+linkCommands("'"+link+"'")+"\n") {
		t.Errorf("RepairAdvice = %q; want the commands for its maker", got)
	}
	if got = RepairAdvice(&linkError{`C:\ProgramData\Wid;get`, ErrUnsafeAccess}); got == "" || strings.Contains(got, "icacls") {
		t.Errorf("RepairAdvice = %q; want words without a command", got)
	}
	page, err := os.ReadFile("../../docs/update-recovery.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{removeLinkCommand("'<link>'"), linkCommands("'<link>'")} {
		if !strings.Contains(strings.ReplaceAll(string(page), "\r\n", "\n"), "\n"+want+"\n") {
			t.Errorf("docs/update-recovery.md does not have the commands of the message:\n%s", want)
		}
	}
}

// Only a path of plain characters is put into a command, and the others are
// shown with their unusual characters escaped.
func TestRepairAdviceForAnUnusualName(t *testing.T) {
	t.Parallel()
	for _, special := range []string{"'", "\u2018", "\u2019", "\u201a", "\u201b", ";", "&", "$", "`", "\u202e", "\u05d0", "\u00a0", "\u0430"} {
		for _, cause := range []error{ErrUntrustedOwner, ErrUnsafeAccess} {
			err := &printableError{&entryError{`C:\ProgramData\Widget\a` + special + "b.db", cause, func() bool { return true }}}
			got := RepairAdvice(err)
			if got == "" || strings.Contains(got, "takeown") || strings.Contains(got, "icacls") {
				t.Errorf("%+q: RepairAdvice = %q; want words without a command", special, got)
			}
			for _, text := range []string{got, err.Error()} {
				if strings.IndexFunc(text, func(r rune) bool { return r > '~' }) >= 0 {
					t.Errorf("%+q is not escaped in %q", special, text)
				}
			}
		}
	}
	if got := printable("a\u202eb"); got != "a<U+202E>b" {
		t.Errorf("printable = %q", got)
	}
}

func TestPowershellQuote(t *testing.T) {
	t.Parallel()
	const in, want = "it's \u2018a\u2019 \u201ab\u201b; c & d", "'it''s \u2018\u2018a\u2019\u2019 \u201a\u201ab\u201b\u201b; c & d'"
	if got := powershellQuote(in); got != want {
		t.Errorf("powershellQuote = %q, want %q", got, want)
	}
}
