// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// A service that the package's script started is left alone, unless it cannot be
// the one that is installed.
func TestSystemdStartRestartsOnlyWhatIsOutOfDate(t *testing.T) {
	for name, tc := range map[string]struct {
		shown, program string
		want           []string
	}{
		"up to date":        {"NeedDaemonReload=no\nMainPID=42\n", "/usr/bin/widget", nil},
		"properties turned": {"MainPID=42\nNeedDaemonReload=no\n", "/usr/bin/widget", nil},
		"not running":       {"NeedDaemonReload=no\nMainPID=0\n", "", nil},
		"unit changed": {
			"NeedDaemonReload=yes\nMainPID=42\n", "/usr/bin/widget",
			[]string{"systemctl daemon-reload", "systemctl restart widget"},
		},
		"program replaced": {
			"MainPID=42\nNeedDaemonReload=no\n", "/usr/bin/widget (deleted)",
			[]string{"systemctl restart widget"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []string
			s := systemd{
				unit: "widget",
				run: func(_ context.Context, command string, args ...string) ([]byte, error) {
					calls = append(calls, command+" "+strings.Join(args, " "))
					if args[0] == "show" {
						return []byte(tc.shown), nil
					}
					return nil, nil
				},
				readlink: func(path string) (string, error) {
					if path != "/proc/42/exe" || tc.program == "" {
						return "", errors.New("no such process")
					}
					return tc.program, nil
				},
			}
			if err := s.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := calls[3:]; !slices.Equal(got, tc.want) {
				t.Errorf("after the start it ran %v, want %v", got, tc.want)
			}
		})
	}
}
