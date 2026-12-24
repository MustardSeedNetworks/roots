// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

func writeEvent(string, bool, string) error { return nil }
