// SPDX-License-Identifier: BUSL-1.1

package securedir

import "testing"

func TestLoadedWithNamesTheProgramAndItsLibraries(t *testing.T) {
	for name, want := range map[string]bool{
		"iperf3.exe": true, "IPERF3.EXE": true, "iperf3.exe.manifest": true, "iperf3.exe.local": true,
		"cygwin1.dll": true, "Cygwin1.DLL": true,
		"other.exe": false, "LICENSE": false, "Tasks": false,
	} {
		if got := loadedWith("iperf3.exe", name); got != want {
			t.Errorf("loadedWith(%q) = %t; want %t", name, got, want)
		}
	}
}
