// SPDX-License-Identifier: BUSL-1.1

package hostservice

import "testing"

func TestInUnit(t *testing.T) {
	for name, tc := range map[string]struct {
		groups string
		want   bool
	}{
		"the service":                 {"0::/system.slice/widget.service\n", true},
		"in a slice of its own":       {"0::/measure.slice/widget.service\n", true},
		"in a group below it":         {"0::/system.slice/widget.service/workers\n", true},
		"in a container":              {"0::/widget.service\n", true},
		"older control groups":        {"4:memory:/\n1:name=systemd:/system.slice/widget.service\n0::/\n", true},
		"its update":                  {"0::/system.slice/widget-update.service\n", false},
		"a shell":                     {"0::/user.slice/user-1000.slice/session-3.scope\n", false},
		"a person's unit of its name": {"0::/user.slice/user-1000.slice/user@1000.service/app.slice/widget.service\n", false},
		"a container that hides it":   {"0::/\n", false},
		"nothing":                     {"", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := inUnit(tc.groups, "widget.service"); got != tc.want {
				t.Errorf("inUnit(%q) = %v, want %v", tc.groups, got, tc.want)
			}
		})
	}
}
