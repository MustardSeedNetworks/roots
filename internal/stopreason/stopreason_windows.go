// SPDX-License-Identifier: BUSL-1.1

package stopreason

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const (
	servicesKey = `SYSTEM\CurrentControlSet\Services\`
	// parameters is where Windows leaves a service room for its own values. It
	// goes with the service, and takes its rights from the service's key.
	parameters = "Parameters"
	valueName  = "LastStopReason"
)

// Store keeps r for service, in place of an earlier one.
func Store(service string, r Reason) error {
	// Opened first, so that nothing is made for a service that is not registered.
	parent, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+service, registry.CREATE_SUB_KEY)
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	key, _, err := registry.CreateKey(parent, parameters, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = key.Close() }()
	return key.SetStringsValue(valueName, encode(r))
}

// Clear forgets what is kept for service.
func Clear(service string) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+service+`\`+parameters, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = key.Close() }()
	if err = key.DeleteValue(valueName); errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

// Read returns what is kept for service, which may be nothing.
func Read(service string) (Reason, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+service+`\`+parameters, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return Reason{}, nil
	}
	if err != nil {
		return Reason{}, err
	}
	defer func() { _ = key.Close() }()
	lines, _, err := key.GetStringsValue(valueName)
	if errors.Is(err, registry.ErrNotExist) {
		return Reason{}, nil
	}
	if err != nil {
		return Reason{}, err
	}
	return decode(lines)
}
