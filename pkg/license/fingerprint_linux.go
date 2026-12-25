// SPDX-License-Identifier: BUSL-1.1

package license

// machineID returns the systemd machine ID.
func machineID() (string, error) {
	return readMachineID(machineIDPath)
}
