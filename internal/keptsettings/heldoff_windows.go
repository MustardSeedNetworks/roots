// SPDX-License-Identifier: BUSL-1.1

package keptsettings

import (
	"encoding/json"
	"fmt"

	"golang.org/x/sys/windows"
)

// heldOffKey has a value for each service that [HoldOff] named. Everyone may read
// it, so that a service's status can say why it is off.
const heldOffKey = "ServiceHeldOff"

// Start is how a service starts: Windows' number for the type, and the delay.
// Installer says that an installer has disabled it, and not the updater.
type Start struct {
	Type      uint32 `json:"type"`
	Delayed   bool   `json:"delayed,omitempty"`
	Installer bool   `json:"installer,omitempty"`
}

// HoldOff records how service starts, before an upgrade disables it, and is on the
// disk when it returns.
func HoldOff(service string, start Start) error {
	data, err := json.Marshal(start)
	if err != nil {
		return err
	}
	return keep(heldOffKey, keyAccess, service, data)
}

// HeldOff is what [HoldOff] recorded for service, or nil. The service is off because of
// it only if it is disabled.
func HeldOff(service string) (*Start, error) {
	data, err := kept(heldOffKey, service)
	if data == nil || err != nil {
		return nil, err
	}
	var start Start
	if json.Unmarshal(data, &start) != nil || start.Type != windows.SERVICE_AUTO_START && start.Type != windows.SERVICE_DEMAND_START {
		return nil, fmt.Errorf(`the value %q of HKLM\%s\%s is damaged. Delete it in the registry editor, `+
			"and set how the service starts in the list of services", service, vendorKey, heldOffKey)
	}
	return &start, nil
}

// DropHeldOff removes what [HoldOff] recorded, once the service starts as before.
func DropHeldOff(service string) error {
	return drop(heldOffKey, service, func() error { return FlushService(service) })
}
