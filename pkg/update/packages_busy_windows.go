// SPDX-License-Identifier: BUSL-1.1

package update

// lockHolder is for the package managers of Linux. Windows Installer says itself that it is
// busy (msiInstallAlreadyRunning).
func lockHolder(string) (pid int, held bool) { return 0, false }
