// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

import (
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// testDataDirTrust is empty off Windows: securedir already trusts the
// effective user there.
func testDataDirTrust(*testing.T) securedir.Options { return securedir.Options{} }
