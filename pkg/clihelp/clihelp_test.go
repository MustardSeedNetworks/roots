// SPDX-License-Identifier: BUSL-1.1

package clihelp

import "testing"

func TestWindowsExample(t *testing.T) {
	t.Parallel()
	const note = administratorNote + "\n\n"
	for name, tc := range map[string]struct{ example, want string }{
		"nothing to change": {"  # Up?\n  seed status --json", "  # Up?\n  seed status --json"},
		"one line":          {"  sudo seed setup reset", note + "  seed setup reset"},
		"the service's account": {
			"  sudo systemctl stop seed\n  sudo -u seed seed compact-database\n  sudo systemctl start seed",
			note + "  seed service stop\n  seed compact-database\n  seed service start",
		},
		"steps": {"  sudo systemctl start seed && sudo seed install-ca", note + "  seed service start\n  seed install-ca"},
		"a password file": {
			"  sudo seed setup --password-stdin < pw",
			note + `  cmd /c "seed setup --password-stdin < pw"`,
		},
		"only the block that cannot run goes": {
			"  # Mac\n  sudo launchctl unload x.plist\n  sudo seed setup\n\n  # Yours\n  seed status",
			"  # Yours\n  seed status",
		},
		"note once":          {"  sudo seed a\n\n  sudo seed b", note + "  seed a\n\n  seed b"},
		"a Unix folder":      {"  seed completion bash > /etc/bash_completion.d/seed", ""},
		"a folder in a flag": {"  seed serve --config=/etc/seed.json", ""},
		"the null device":    {"  seed status >/dev/null", ""},
		"shell syntax":       {"  seed status || echo down", ""},
		"a pipe out of it":   {"  seed status | head", ""},
		"a pipe into it":     {"  vault read pw | seed setup --password-stdin", ""},
		"a URL is no folder": {"  seed update --source https://mirror/seed", "  seed update --source https://mirror/seed"},
		"empty":              {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := WindowsExample("seed", tc.example); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
