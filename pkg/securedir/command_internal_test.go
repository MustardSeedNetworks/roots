// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"encoding/json"
	"fmt"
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

func TestRepairStep(t *testing.T) {
	t.Parallel()
	const path = `C:\ProgramData\Widget\it's.db`
	for name, tt := range map[string]struct {
		err  error
		want string
	}{
		"owner":  {&entryError{path, fmt.Errorf("%w: owned by x", ErrUntrustedOwner)}, `takeown /A /F 'C:\ProgramData\Widget\it''s.db'`},
		"access": {&entryError{path, ErrUnsafeAccess}, `icacls 'C:\ProgramData\Widget\it''s.db' /reset`},
		"link":   {fmt.Errorf("%w: %s", ErrReparsePoint, path), ""},
	} {
		step, ok := RepairStep(fmt.Errorf("verify: %w", tt.err))
		if ok != (tt.want != "") || step.Command != tt.want || ok && (step.File != path || step.Shell != ShellPowerShellAdmin) {
			t.Errorf("%s: RepairStep = %+v, %t; want %q", name, step, ok, tt.want)
		}
	}
}
