// SPDX-License-Identifier: BUSL-1.1

package servicestop

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
)

const (
	servicesKey  = `SYSTEM\CurrentControlSet\Services\`
	delayedStart = "DelayedAutostart"
)

// Disable keeps Windows from starting the service, and records before that how it
// started. [Release] puts that back. One that is disabled already stays as it is, and the
// answer is false.
func Disable(s *mgr.Service) (bool, error) {
	config, err := s.Config()
	if err != nil || config.StartType == mgr.StartDisabled {
		return false, err
	}
	delayed, err := delay(s.Name)
	if err != nil {
		return false, fmt.Errorf("read whether the service starts later: %w", err)
	}
	note := func() error {
		if err := keptsettings.HoldOff(s.Name, keptsettings.Start{Type: config.StartType, Delayed: delayed}); err != nil {
			return fmt.Errorf("note how the service starts: %w", err)
		}
		return nil
	}
	if err = note(); err != nil {
		return false, err
	}
	if err = setStart(s, mgr.StartDisabled); err != nil {
		return false, err
	}
	// A [Held] in between has taken the first record for a stale one.
	return true, note()
}

// Held is how the service started before [Disable], or nil if it is not off because of
// that. Once somebody has set the start type, the record goes: a service that they disable
// later is off because of them.
func Held(s *mgr.Service) (*keptsettings.Start, error) {
	start, err := keptsettings.HeldOff(s.Name)
	if err != nil || start == nil {
		return nil, err
	}
	config, err := s.Config()
	if err != nil {
		return nil, err
	}
	if config.StartType != mgr.StartDisabled {
		_ = keptsettings.DropHeldOff(s.Name) // takes an administrator, and a later call tries again
		return nil, nil
	}
	return start, nil
}

// Release undoes [Disable], and does nothing without one.
func Release(s *mgr.Service) error {
	start, err := Held(s)
	if err != nil {
		return err
	}
	if start != nil {
		if err = setStart(s, start.Type); err == nil && start.Delayed {
			err = setDelayed(s, start.Type)
		}
		if err != nil {
			return fmt.Errorf("set how the service starts, as it was before: %w", err)
		}
	}
	return keptsettings.DropHeldOff(s.Name)
}

func setStart(s *mgr.Service, start uint32) error {
	err := windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, start, windows.SERVICE_NO_CHANGE,
		nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		return err
	}
	return keptsettings.FlushService(s.Name)
}

// delay is the noted one, which a service that is not automatic can have too.
func delay(service string) (bool, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+service, registry.QUERY_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()
	on, _, err := key.GetIntegerValue(delayedStart)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return on != 0, err
}

// setDelayed is refused by Windows for a service that is not automatic. The delay of
// one is only kept in the registry, for when somebody makes it so again.
func setDelayed(s *mgr.Service, start uint32) error {
	if start == mgr.StartAutomatic {
		info := windows.SERVICE_DELAYED_AUTO_START_INFO{IsDelayedAutoStartUp: 1}
		return windows.ChangeServiceConfig2(s.Handle, windows.SERVICE_CONFIG_DELAYED_AUTO_START_INFO, (*byte)(unsafe.Pointer(&info)))
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+s.Name, registry.SET_VALUE)
	if err != nil {
		return err
	}
	return errors.Join(key.SetDWordValue(delayedStart, 1), key.Close())
}
