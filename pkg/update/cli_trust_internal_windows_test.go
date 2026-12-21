// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// testDataDirTrust trusts the account running the tests: securedir's Windows
// trust set has no implicit effective user, and t.TempDir() lives in that
// account's profile.
func testDataDirTrust(t *testing.T) securedir.Options {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return securedir.Options{ExtraTrustedSIDs: []string{user.User.Sid.String()}}
}
