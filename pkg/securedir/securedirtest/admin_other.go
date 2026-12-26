// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package securedirtest

import "testing"

func runAdminOnly(m *testing.M) int { return m.Run() }
