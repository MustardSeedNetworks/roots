// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package securedir

func verifyProgram(string, string, bool) (bool, error) { return false, nil }
