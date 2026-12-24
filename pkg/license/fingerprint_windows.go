// SPDX-License-Identifier: BUSL-1.1

package license

import "golang.org/x/sys/windows/registry"

// machineID returns MachineGuid, which Windows Setup makes for each installation
// and every account can read. The 64-bit view is where it is, also for a 32-bit
// process.
func machineID() (string, error) {
	const unreadable = "MachineGuid in HKLM\\" + machineGUIDKey +
		" cannot be read, so a license cannot be bound to this computer."
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, machineGUIDKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", noIdentity(ReasonNoMachineGUID, unreadable, err)
	}
	defer func() { _ = key.Close() }()
	value, _, err := key.GetStringValue("MachineGuid")
	if err != nil {
		return "", noIdentity(ReasonNoMachineGUID, unreadable, err)
	}
	return checkMachineGUID(value)
}
