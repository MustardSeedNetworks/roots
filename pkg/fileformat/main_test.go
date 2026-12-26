// SPDX-License-Identifier: BUSL-1.1

package fileformat_test

import (
	"os"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir/securedirtest"
)

func TestMain(m *testing.M) { os.Exit(securedirtest.RunAdminOnly(m)) }
