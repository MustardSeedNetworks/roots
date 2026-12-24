// SPDX-License-Identifier: BUSL-1.1

package hostservice

import (
	"os"
	"slices"
	"strings"
)

// Running reports whether this process is the service. The kernel is asked for the
// process's control group, which systemd names after the unit; no setting or drop-in
// of the unit changes that. It is false where the host hides the group, as a
// container may, and under a copy of the unit with another name.
func (s Service) Running() bool {
	groups, err := os.ReadFile("/proc/self/cgroup")
	return err == nil && inUnit(string(groups), s.Unit)
}

// inUnit reports whether a line of /proc/self/cgroup, such as
// 0::/system.slice/widget.service, is in the system's unit. A person's own units
// are below user.slice and may have the same name.
func inUnit(groups, unit string) bool {
	for line := range strings.Lines(groups) {
		_, path, _ := strings.Cut(strings.TrimSpace(line), "/")
		parts := strings.Split(path, "/")
		if slices.Contains(parts, unit) && !slices.Contains(parts, "user.slice") {
			return true
		}
	}
	return false
}
