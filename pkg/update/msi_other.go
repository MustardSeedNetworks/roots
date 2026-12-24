// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

// installerFor finds no Windows Installer package outside Windows.
func installerFor(WindowsPackage, string) (installer, error) { return nil, nil }

func packageAt(WindowsPackage, string) (installer, error) { return nil, nil }
