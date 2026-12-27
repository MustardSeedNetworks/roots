// SPDX-License-Identifier: BUSL-1.1

package update

import "context"

// RealInstaller asks Windows about its installer, and has the updater wait for its turn no
// longer than for one more try.
func RealInstaller() (done func()) {
	was := msiBusyTimeout
	askInstaller, msiBusyTimeout = windowsInstaller, 0
	return func() { askInstaller, msiBusyTimeout = nil, was }
}

// ApplyPackage installs the package at file for the program exe.
func ApplyPackage(ctx context.Context, exe, file string) error {
	// None is installed under this code.
	packaged := msiPackage{upgradeCode: "{6F0C1B7E-58E2-4D55-9B2C-6A2F7C0B5A11}"}
	return msiMethod{windowsMethod: windowsMethod{name: "widget", exe: exe}, run: ExecRunner, installer: packaged, running: "0.28.0"}.Apply(ctx, file)
}
