// SPDX-License-Identifier: BUSL-1.1

package iperf3

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

const program = "iperf3.exe"

// wingetDirs returns where `winget install --scope machine ar51an.iPerf3` puts the
// program. winget adds the name of the source to the package's, and an upgrade replaces
// what is in the folder, so there is one folder for each source and not for each version.
func wingetDirs() []string {
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return nil
	}
	dirs, err := filepath.Glob(filepath.Join(programs, "WinGet", "Packages", "ar51an.iPerf3_*"))
	if err != nil {
		return nil
	}
	return dirs
}
