// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package update

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	serviceStateTimeout = 30 * time.Second
	servicePollInterval = 250 * time.Millisecond
)

// serviceHandle is the part of *mgr.Service the update uses.
type serviceHandle interface {
	Query() (svc.Status, error)
	Control(c svc.Cmd) (svc.Status, error)
	Start(args ...string) error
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
	// stopped records that Stop took a running service down, so Start brings
	// back only what the update stopped: a service the operator left stopped
	// stays stopped.
	stopped bool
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
	}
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
	c.stopped = true
	c.environment = environment
	if current, err := c.readEnvironment(); err == nil && len(current) > 0 {
		c.environment = current
	}
}

func (c *scmService) stop(ctx context.Context, handle serviceHandle) error {
	st, err := handle.Query()
	if err != nil {
		return fmt.Errorf("query service: %w", err)
	}
	if st.State == svc.Stopped {
		return nil
	}
	if _, err = handle.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return fmt.Errorf("stop service: %w", err)
	}
	if err = waitForState(ctx, c.name, handle, svc.Stopped); err != nil {
		return err
	}
	c.stopped = true
	return nil
}

func (c *scmService) Start(ctx context.Context) error {
	handle, closeFn, err := c.open()
	if err == nil && handle == nil && c.stopped {
		err = fmt.Errorf("service %s is not installed any more", c.name) // cut off between two packages
	}
	if err != nil || handle == nil {
		return err
	}
	defer closeFn()
	if err = c.restoreEnvironment(ctx, handle); err != nil {
		return err
	}
	if !c.stopped {
		return nil
	}
	if err = handle.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("start service: %w", err)
	}
	if err = waitForState(ctx, c.name, handle, svc.Running); err != nil {
		return err
	}
	c.stopped = false
	return nil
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

// waitForState polls the service until it reports want. A service that is
// Stopped while Running is wanted has failed to start.
func waitForState(ctx context.Context, name string, handle serviceHandle, want svc.State) error {
	deadline := time.Now().Add(serviceStateTimeout)
	for {
		st, err := handle.Query()
		if err != nil {
			return fmt.Errorf("query service: %w", err)
		}
		if st.State == want {
			return nil
		}
		if want == svc.Running && st.State == svc.Stopped {
			return errors.New("the service stopped instead of starting")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("service %s did not reach state %d within %s",
				name, want, serviceStateTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(servicePollInterval):
		}
	}
}

// StartWindowsTask runs the product's scheduled update task now. Windows has
// no file watch for the task to start on, so a daemon calls this after it
// writes or raises a request, which would otherwise wait for the task's daily
// run. A daemon that runs as LocalSystem may start it.
func StartWindowsTask(ctx context.Context, task string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return fmt.Errorf("locate schtasks.exe: %w", err)
	}
	_, err = ExecRunner(ctx, filepath.Join(system, "schtasks.exe"), "/Run", "/TN", task)
	return err
}
