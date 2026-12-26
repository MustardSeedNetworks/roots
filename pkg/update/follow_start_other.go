// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

import "github.com/MustardSeedNetworks/roots/pkg/winservice"

func openStatus(string) (func() (serviceStatus, error), func(), error) {
	return nil, nil, winservice.ErrUnsupported
}
