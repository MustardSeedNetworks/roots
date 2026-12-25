// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package keptsettings

// Point does nothing off Windows, where a package leaves a service its settings.
func Point(string, string) error { return nil }

// Forget does nothing off Windows.
func Forget(string, string) error { return nil }

// Drop does nothing off Windows.
func Drop(string) error { return nil }

// Folder is always empty off Windows.
func Folder(string) (string, error) { return "", nil }

// Environment is always empty off Windows.
func Environment(string) ([]string, error) { return nil, nil }
