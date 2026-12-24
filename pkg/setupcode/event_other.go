// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package setupcode

// reportEvent does nothing: the packages of these systems show what Reset says.
func reportEvent(string, error) {}
