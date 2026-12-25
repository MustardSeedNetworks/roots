// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package stopreason

// Read finds nothing off Windows, where the service manager keeps the reason.
func Read(string) (Reason, error) { return Reason{}, nil }
