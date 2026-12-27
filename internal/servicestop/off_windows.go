// SPDX-License-Identifier: BUSL-1.1

package servicestop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"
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
// answer is false. With installer the service is the installer's from then on, also if the
// updater had disabled it.
func Disable(s *mgr.Service, installer bool) (disabled bool, err error) {
	err = locked(s.Name, func() error {
		config, err := s.Config()
		if err != nil {
			return err
		}
		if config.StartType == mgr.StartDisabled {
			start, err := keptsettings.HeldOff(s.Name)
			if err != nil || start == nil || !installer || start.Installer {
				return err
			}
			start.Installer = true
			return note(s, *start)
		}
		delayed, err := delay(s.Name)
		if err != nil {
			return fmt.Errorf("read whether the service starts later: %w", err)
		}
		if err = note(s, keptsettings.Start{Type: config.StartType, Delayed: delayed, Installer: installer}); err != nil {
			return err
		}
		err = setStart(s, mgr.StartDisabled)
		disabled = err == nil
		return err
	})
	return disabled, err
}

func note(s *mgr.Service, start keptsettings.Start) error {
	if err := keptsettings.HoldOff(s.Name, start); err != nil {
		return fmt.Errorf("note how the service starts: %w", err)
	}
	return nil
}

// Held is how the service started before [Disable], or nil if it is not off because of
// that. It only looks: the record can be there a moment before the service is disabled.
func Held(s *mgr.Service) (*keptsettings.Start, error) {
	start, err := keptsettings.HeldOff(s.Name)
	if err != nil || start == nil {
		return nil, err
	}
	config, err := s.Config()
	if err != nil || config.StartType != mgr.StartDisabled {
		return nil, err
	}
	return start, nil
}

// SetStart sets how the service starts, for good, and ends the record of a [Disable].
// The delay of a service that is not automatic is for when somebody makes it so.
func SetStart(s *mgr.Service, start uint32, delayed bool) error {
	return locked(s.Name, func() error {
		if err := setStart(s, start); err != nil {
			return err
		}
		if err := setDelayed(s, start, delayed); err != nil {
			return fmt.Errorf("delayed start: %w", err)
		}
		return keptsettings.DropHeldOff(s.Name)
	})
}

// Release undoes [Disable], and does nothing without one. What an installer has disabled
// stays so while Windows Installer works. Release waits up to patience for the end of
// that, or until ctx ends, and is [ErrInstallerRuns] then. It tries once in any case.
func Release(ctx context.Context, s *mgr.Service, patience time.Duration) error {
	for until := time.Now().Add(patience); ; {
		err := locked(s.Name, func() error { return release(s, true) })
		if !errors.Is(err, ErrInstallerRuns) || time.Now().After(until) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", err, ctx.Err())
		case <-time.After(pollInterval):
		}
	}
}

// Tidy ends the record of a service that is not disabled any more, because somebody has
// set its start type or a [Release] was cut off. A service that they disable later is off
// because of them. Every run of the updater or the installer begins with it.
func Tidy(s *mgr.Service) error {
	return locked(s.Name, func() error { return release(s, false) })
}

// release drops the record last, so that whatever fails is done again. The caller has the lock.
func release(s *mgr.Service, enable bool) error {
	start, err := keptsettings.HeldOff(s.Name)
	if err != nil || start == nil {
		return err
	}
	config, err := s.Config()
	if err != nil {
		return err
	}
	now := config.StartType
	if now == mgr.StartDisabled {
		if !enable {
			return nil
		}
		if start.Installer {
			if runs, err := installerRuns(); err != nil || runs {
				return cmp.Or(err, ErrInstallerRuns)
			}
		}
		if err = setStart(s, start.Type); err != nil {
			return fmt.Errorf("set how the service starts, as it was before: %w", err)
		}
		now = start.Type
	}
	if now == start.Type && start.Delayed {
		if err = setDelayed(s, now, true); err != nil {
			return fmt.Errorf("set that the service starts later, as it did before: %w", err)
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
func setDelayed(s *mgr.Service, start uint32, on bool) error {
	if start == mgr.StartAutomatic {
		var info windows.SERVICE_DELAYED_AUTO_START_INFO
		if on {
			info.IsDelayedAutoStartUp = 1
		}
		return windows.ChangeServiceConfig2(s.Handle, windows.SERVICE_CONFIG_DELAYED_AUTO_START_INFO, (*byte)(unsafe.Pointer(&info)))
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+s.Name, registry.SET_VALUE)
	if err != nil {
		return err
	}
	if on {
		err = key.SetDWordValue(delayedStart, 1)
	} else if err = key.DeleteValue(delayedStart); errors.Is(err, registry.ErrNotExist) {
		err = nil
	}
	return errors.Join(err, key.Close())
}
