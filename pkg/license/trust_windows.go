// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"fmt"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// currentUserTrust trusts the account running the process. securedir's
// Windows trust set has no implicit effective user, so a per-user directory
// would otherwise be refused as untrusted.
func currentUserTrust() (securedir.Options, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return securedir.Options{}, fmt.Errorf("read the process user: %w", err)
	}
	return securedir.Options{ExtraTrustedSIDs: []string{user.User.Sid.String()}}, nil
}
