// SPDX-License-Identifier: BUSL-1.1

// Package securedirtest helps products test, on Windows, what verifies a path and what
// a command does for a user who is no administrator. Test runners have an
// administrator's rights and a temporary directory that belongs to their own user, so
// without this the first is refused and nobody sees the second.
//
// It is for tests alone: outside "go test" it panics.
package securedirtest

import "testing"

// RunAdminOnly is [testing.M.Run] for a TestMain whose tests need directories that only
// administrators can change, as a service's own are. On Windows the user's temporary
// directory gives that user access, so everything that verifies a path refuses it. There
// the tests get a temporary directory below ProgramData, unless only administrators can
// change the one they have, and what they create belongs to Administrators, so they need
// an elevated shell. Elsewhere it is m.Run alone.
func RunAdminOnly(m *testing.M) int {
	if !testing.Testing() {
		panic("securedirtest: RunAdminOnly is only available under go test")
	}
	return runAdminOnly(m)
}
