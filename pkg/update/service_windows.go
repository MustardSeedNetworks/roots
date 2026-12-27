// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/msihelper"
	"github.com/MustardSeedNetworks/roots/internal/servicestop"
)

const (
	serviceStateTimeout = 30 * time.Second
	// installerPatience is what a run waits for an installer that has the service disabled.
	// The next run can be a day away.
	installerPatience = 2 * time.Minute
	// restartPatience is what the end of an undoing waits for restarts that are planned.
	restartPatience     = 10 * time.Minute
	servicePollInterval = 250 * time.Millisecond
)

// serviceHandle is the part of *mgr.Service the update uses.
type serviceHandle interface {
	servicestop.Service
	Start(args ...string) error
	Config() (mgr.Config, error)
}

// scmService drives the product's service through the service control manager.
// open returns a nil handle, and no error, when the service is not installed.
type scmService struct {
	name string
	open func() (serviceHandle, func(), error)
	// readEnvironment and writeEnvironment are the service's own environment,
	// which holds the settings an operator gave it.
	readEnvironment  func() ([]string, error)
	writeEnvironment func([]string) error
	// environment is what the service had at the first Stop. A package that
	// registers the service again drops it, so Start puts it back.
	environment []string
	// disable keeps Windows from starting the service, release undoes that, and held is
	// whether it was done.
	disable func(serviceHandle) (bool, error)
	release func(context.Context, serviceHandle, time.Duration) error
	held    func(serviceHandle) (bool, error)
	tidy    func(serviceHandle) error
	// refused is that this run has waited for an installer already.
	refused bool
	// say gets a line about what the stop waits for.
	say func(string)
	// known records that there was a service before anything was installed.
	known bool
}

func newServiceController(name string) serviceController {
	if name == "" {
		return nil
	}
	return &scmService{
		name:             name,
		open:             func() (serviceHandle, func(), error) { return openService(name) },
		readEnvironment:  func() ([]string, error) { return readEnvironment(name) },
		writeEnvironment: func(env []string) error { return writeEnvironment(name, env) },
		disable:          func(h serviceHandle) (bool, error) { return servicestop.Disable(h.(*mgr.Service), false) },
		release: func(ctx context.Context, h serviceHandle, patience time.Duration) error {
			return servicestop.Release(ctx, h.(*mgr.Service), patience)
		},
		held: func(h serviceHandle) (bool, error) {
			start, err := servicestop.Held(h.(*mgr.Service))
			return start != nil, err
		},
		tidy: func(h serviceHandle) error { return servicestop.Tidy(h.(*mgr.Service)) },
		say:  func(string) {},
	}
}

func init() {
	askInstaller = servicestop.InstallerRuns
	leftUpgrade = func(service string) bool { return service != "" && msihelper.LeftUpgrade(service) }
}

// sinceBoot goes on over a shutdown with fast startup.
func sinceBoot() time.Duration { return windows.DurationSinceBoot() }

// settleLeftUpgrade ends an upgrade by hand that was cut off before its last step.
func settleLeftUpgrade(service string, out io.Writer) error {
	if service == "" {
		return nil
	}
	return msihelper.SettleLeft(service, out)
}

func openService(name string) (serviceHandle, func(), error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, nil, fmt.Errorf("connect to the service manager: %w", err)
	}
	s, err := m.OpenService(name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		_ = m.Disconnect()
		return nil, nil, nil
	}
	if err != nil {
		_ = m.Disconnect()
		return nil, nil, fmt.Errorf("open service %s: %w", name, err)
	}
	return s, func() { _ = s.Close(); _ = m.Disconnect() }, nil
}

func (c *scmService) Installed() bool {
	handle, closeFn, err := c.open()
	if err != nil || handle == nil {
		return false
	}
	closeFn()
	return true
}

func (c *scmService) Stop(ctx context.Context) error {
	handle, closeFn, err := c.open()
	if err != nil || handle == nil {
		return err
	}
	defer closeFn()
	c.known = true
	if c.environment == nil {
		if c.environment, err = c.readEnvironment(); err != nil {
			return err
		}
	}
	return c.stop(ctx, handle)
}

func (c *scmService) Environment() []string { return c.environment }

// Resume keeps an environment the service has now: a package leaves none, so an
// operator set it after the run was cut short.
func (c *scmService) Resume(environment []string) {
	c.known = true
	c.environment = environment
	if current, err := c.readEnvironment(); err == nil && len(current) > 0 {
		c.environment = current
	}
}

func (c *scmService) stop(ctx context.Context, handle serviceHandle) error {
	err := servicestop.ForUpgrade(ctx, handle, servicestop.Upgrade{
		Timeout: serviceStateTimeout, Disable: func() (bool, error) { return c.disable(handle) }, Say: c.say,
	})
	if err != nil {
		return fmt.Errorf("service %s: %w", c.name, err)
	}
	return nil
}

// Down takes a service that ended with an error for one that has failed, and one
// that Windows is still to start after a boot for one that runs. So it does one that an
// upgrade has disabled, which only happens to a service that should run.
func (c *scmService) Down() (bool, error) {
	handle, closeFn, err := c.open()
	if err != nil || handle == nil {
		return false, err
	}
	defer closeFn()
	config, err := handle.Config()
	if err != nil {
		return false, fmt.Errorf("read the settings of service %s: %w", c.name, err)
	}
	if config.StartType == mgr.StartDisabled {
		if held, heldErr := c.held(handle); held || heldErr != nil {
			return false, heldErr
		}
		return false, c.disabled()
	}
	st, err := handle.Query()
	if err != nil {
		return false, fmt.Errorf("query service: %w", err)
	}
	ended := windows.Errno(st.Win32ExitCode)
	return st.State == svc.Stopped && (ended == windows.ERROR_SUCCESS ||
		ended == windows.ERROR_SERVICE_NEVER_STARTED && config.StartType != mgr.StartAutomatic), nil
}

// HeldOff is whether an upgrade has disabled the service.
func (c *scmService) HeldOff() (bool, error) {
	handle, closeFn, err := c.open()
	if err != nil || handle == nil {
		return false, err
	}
	defer closeFn()
	return c.held(handle)
}

// Release lets the service start as before the upgrade.
func (c *scmService) Release(ctx context.Context) error {
	return c.with(func(h serviceHandle) error { return c.letStart(ctx, h) })
}

// StopForGood also waits until Windows starts the service no more after a failure. It
// is for when nothing is replaced any more, so the service need not be disabled for that.
func (c *scmService) StopForGood(ctx context.Context) error {
	return c.with(func(h serviceHandle) error {
		if err := servicestop.ForGoodWithin(ctx, h, serviceStateTimeout, restartPatience, c.say); errors.Is(err, servicestop.ErrMayRestart) {
			return errMayStart
		} else if err != nil {
			return fmt.Errorf("service %s: %w", c.name, err)
		}
		return nil
	})
}

// letStart waits for an installer once in a run, however often the run ends in it.
func (c *scmService) letStart(ctx context.Context, handle serviceHandle) error {
	patience := installerPatience
	if c.refused {
		patience = 0
	}
	err := c.release(ctx, handle, patience)
	c.refused = errors.Is(err, servicestop.ErrInstallerRuns)
	return err
}

// Tidy forgets an upgrade's disabling if somebody has set the start type since.
func (c *scmService) Tidy() error { return c.with(c.tidy) }

func (c *scmService) with(do func(serviceHandle) error) error {
	handle, closeFn, err := c.open()
	if err != nil || handle == nil {
		return err
	}
	defer closeFn()
	return do(handle)
}

func (c *scmService) Say(say func(string)) (before func(string)) {
	before, c.say = c.say, say
	return before
}

func (c *scmService) disabled() error {
	return disabledError(c.name, "sc.exe config "+c.name+" start= auto")
}

func (c *scmService) Start(ctx context.Context) error {
	handle, closeFn, err := c.open()
	if err == nil && handle == nil && c.known {
		err = fmt.Errorf("service %s is not installed any more", c.name) // cut off between two packages
	}
	if err != nil || handle == nil {
		return err
	}
	defer closeFn()
	if err = c.restoreEnvironment(ctx, handle); err != nil {
		return err
	}
	if err = c.letStart(ctx, handle); err != nil {
		return err
	}
	if err = handle.Start(); errors.Is(err, windows.ERROR_SERVICE_DISABLED) {
		return c.disabled()
	} else if err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("start service: %w", err)
	}
	return waitRunning(ctx, c.name, handle)
}

// restoreEnvironment gives the service the environment it had at the first
// Stop. A running service read its environment when it started, so it is
// stopped first, and Start starts it again.
func (c *scmService) restoreEnvironment(ctx context.Context, handle serviceHandle) error {
	if len(c.environment) == 0 {
		return nil
	}
	current, err := c.readEnvironment()
	if err != nil || slices.Equal(current, c.environment) {
		return err
	}
	if err = c.stop(ctx, handle); err != nil {
		return err
	}
	return c.writeEnvironment(c.environment)
}

const servicesKey = `SYSTEM\CurrentControlSet\Services\`

// readEnvironment returns nil when the service has none.
func readEnvironment(name string) ([]string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+name, registry.QUERY_VALUE)
	if err != nil {
		return nil, fmt.Errorf("read the settings of service %s: %w", name, err)
	}
	defer key.Close()
	env, _, err := key.GetStringsValue("Environment")
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the environment of service %s: %w", name, err)
	}
	return env, nil
}

func writeEnvironment(name string, env []string) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+name, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open the settings of service %s: %w", name, err)
	}
	defer key.Close()
	if err = key.SetStringsValue("Environment", env); err != nil {
		return fmt.Errorf("restore the environment of service %s: %w", name, err)
	}
	return nil
}

// waitRunning polls the service until it runs. One that is stopped has failed to
// start.
func waitRunning(ctx context.Context, name string, handle serviceHandle) error {
	deadline := time.Now().Add(serviceStateTimeout)
	for {
		st, err := handle.Query()
		if err != nil {
			return fmt.Errorf("query service: %w", err)
		}
		if st.State == svc.Running {
			return nil
		}
		if st.State == svc.Stopped {
			return errors.New("the service stopped instead of starting")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("service %s did not start within %s", name, serviceStateTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(servicePollInterval):
		}
	}
}

func systemDirectory() (string, error) { return windows.GetSystemDirectory() }
