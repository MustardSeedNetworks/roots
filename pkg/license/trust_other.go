// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package license

import "github.com/MustardSeedNetworks/roots/pkg/securedir"

// currentUserTrust is empty off Windows: securedir already trusts the
// effective user there.
func currentUserTrust() (securedir.Options, error) {
	return securedir.Options{}, nil
}
