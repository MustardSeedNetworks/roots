// SPDX-License-Identifier: BUSL-1.1

package keptsettings

import (
	"encoding/json"
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// heldOffKey has a value for each service that [HoldOff] named. Everyone may read
// it, so that a service's status can say why it is off.
const heldOffKey = "ServiceHeldOff"

// Start is how a service starts: Windows' number for the type, and the delay.
type Start struct {
	Type    uint32 `json:"type"`
	Delayed bool   `json:"delayed,omitempty"`
}

// HoldOff records how service starts, before an upgrade disables it, and is on the
// disk when it returns.
func HoldOff(service string, start Start) error {
	data, err := json.Marshal(start)
	if err != nil {
		return err
	}
	vendor, err := openVendorKey()
	if err != nil {
		return err
	}
	defer vendor.Close()
	key, err := createKey(vendor, heldOffKey, keyAccess, 0)
	if err != nil {
		return err
	}
	defer key.Close()
	if err = key.SetBinaryValue(service, data); err != nil {
		return err
	}
	return flush(key)
}

// HeldOff is what [HoldOff] recorded for service, or nil. The service is off because of
// it only if it is disabled.
func HeldOff(service string) (*Start, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, vendorKey+`\`+heldOffKey,
		registry.QUERY_VALUE|windows.READ_CONTROL|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer key.Close()
	if err = onlyAdministratorsWrite(key); err != nil {
		return nil, err
	}
	data, _, err := key.GetBinaryValue(service)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var start Start
	if json.Unmarshal(data, &start) != nil || start.Type > windows.SERVICE_DEMAND_START {
		return nil, fmt.Errorf(`the value %q of HKLM\%s\%s is damaged. Delete it in the registry editor, `+
			"and set how the service starts in the list of services", service, vendorKey, heldOffKey)
	}
	return &start, nil
}

// DropHeldOff removes what [HoldOff] recorded, once the service starts as before.
func DropHeldOff(service string) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, vendorKey+`\`+heldOffKey,
		registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer key.Close()
	if _, _, err = key.GetValue(service, nil); errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	// The start type is in another hive, as in [Forget].
	if err = FlushService(service); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if err = key.DeleteValue(service); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return flush(key)
}
