// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package winservice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

const pollInterval = 250 * time.Millisecond

// Install registers the service, or repoints an existing registration at this
// binary with every setting reapplied, so a reinstall from a newer release
// needs no uninstall. created reports which happened.
func (s Service) Install() (created bool, err error) {
	if err = s.validate(); err != nil {
		return false, err
	}
	exe, err := s.executable()
	if err != nil {
		return false, err
	}
	m, err := connect()
	if err != nil {
		return false, err
	}
	defer func() { _ = m.Disconnect() }()

	svcHandle, err := m.OpenService(s.Name)
	switch {
	case err == nil:
		// UpdateConfig passes every field through, and a zero service type or
		// error control is an invalid parameter, so start from the current one.
		current, cfgErr := svcHandle.Config()
		if cfgErr != nil {
			_ = svcHandle.Close()
			return false, fmt.Errorf("winservice: read service %s: %w", s.Name, cfgErr)
		}
		cfg := s.config(current)
		cfg.BinaryPathName = commandLine(exe, s.Args)
		if err = svcHandle.UpdateConfig(cfg); err != nil {
			_ = svcHandle.Close()
			return false, fmt.Errorf("winservice: update service %s: %w", s.Name, err)
		}
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		created = true
		if svcHandle, err = m.CreateService(s.Name, exe, s.config(mgr.Config{}), s.Args...); err != nil {
			return false, fmt.Errorf("winservice: create service %s: %w", s.Name, err)
		}
	default:
		return false, fmt.Errorf("winservice: open service %s: %w", s.Name, err)
	}
	defer func() { _ = svcHandle.Close() }()

	if err = s.configure(svcHandle); err != nil {
		// A half-configured new registration would start without its
		// environment or recovery; remove it so a retry starts clean.
		if created {
			_ = svcHandle.Delete()
		}
		return false, err
	}
	// A source left registered by an earlier install is not a failure.
	_ = eventlog.InstallAsEventCreate(s.Name, eventlog.Error|eventlog.Warning|eventlog.Info)
	return created, nil
}

// Start starts the service and waits until it is running. A service that
// stops while starting has refused to start, and that is reported at once.
func (s Service) Start() error {
	return s.withService(func(h *mgr.Service) error {
		if err := h.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			return fmt.Errorf("winservice: start service %s: %w", s.Name, err)
		}
		return waitForState(h.Query, Running, StateTimeout)
	})
}

// Stop stops the service, if it is running, and waits until it has stopped.
func (s Service) Stop() error {
	return s.withService(stopAndWait)
}

// Status reports the service's current state.
func (s Service) Status() (State, error) {
	var state State
	err := s.withService(func(h *mgr.Service) error {
		st, err := h.Query()
		if err != nil {
			return fmt.Errorf("winservice: query service %s: %w", s.Name, err)
		}
		state = State(st.State)
		return nil
	})
	return state, err
}

// Uninstall stops the service and removes its registration, its event log source
// and the record of settings that an unfinished update keeps for it. Data the service wrote is left in place.
func (s Service) Uninstall() error {
	err := s.withService(func(h *mgr.Service) error {
		if err := stopAndWait(h); err != nil {
			return err
		}
		if err := h.Delete(); err != nil {
			return fmt.Errorf("winservice: remove service %s: %w", s.Name, err)
		}
		_ = eventlog.Remove(s.Name)
		return keptsettings.Drop(s.Name)
	})
	if errors.Is(err, ErrNotInstalled) {
		// An update that was cut off can have left the record alone. Callers take
		// ErrNotInstalled for done, so a record that stays is another error.
		if dropErr := keptsettings.Drop(s.Name); dropErr != nil {
			return fmt.Errorf("winservice: remove the record of an update of %s: %w", s.Name, dropErr)
		}
	}
	if err != nil {
		return err
	}
	// Delete only marks the service; the SCM removes it once every handle
	// is closed, withService's included. Until then a Status still finds it
	// and an Install fails with ERROR_SERVICE_MARKED_FOR_DELETE.
	return s.waitGone(StateTimeout)
}

func (s Service) waitGone(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		_, err := s.Status()
		switch {
		case errors.Is(err, ErrNotInstalled):
			return nil
		case err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE):
			return err
		case time.Now().After(deadline):
			return fmt.Errorf("winservice: %s still registered %s after removal; another program holds it open", s.Name, timeout)
		}
		time.Sleep(pollInterval)
	}
}

// Run hands the process to the SCM and returns when the service stops. The
// binary calls it when started with [Service.Args].
//
// prepare runs before the service reports Running and does every check that
// can refuse a start (data directory, configuration, credentials), so a
// refusal fails the [Service.Start] that asked for it instead of reporting
// success and dying a moment later. A refusal is written to the Application
// event log under the service's name, as the product's own log may not exist
// yet, with what [securedir.RepairAdvice] says about it. prepare returns the
// function that serves until its context is cancelled by a stop or shutdown
// request.
//
// If that function returns before a stop was requested, the service stops
// with a failure exit code, which is what lets [Recovery] restart it.
func (s Service) Run(prepare func() (run func(context.Context) error, err error)) error {
	inService, err := svc.IsWindowsService()
	if err != nil {
		return fmt.Errorf("winservice: detect service session: %w", err)
	}
	if !inService {
		return ErrNotService
	}
	return svc.Run(s.Name, handler{prepare: prepare, report: s.reportEvent})
}

func (s Service) reportEvent(cause error) {
	log, err := eventlog.Open(s.Name)
	if err != nil {
		return
	}
	defer func() { _ = log.Close() }()
	message := s.Name + " refused to start: " + cause.Error()
	if advice := securedir.RepairAdvice(cause); advice != "" {
		message += "\n" + advice
	}
	_ = log.Error(1, message)
}

// executable is the running binary's real path, refused unless it is inside
// the install directory. Both sides are resolved through symlinks and
// junctions, so what is judged is the file the SCM will run.
func (s Service) executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("winservice: locate this binary: %w", err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", fmt.Errorf("winservice: resolve this binary: %w", err)
	}
	dir, err := filepath.EvalSymlinks(s.InstallDir)
	if err != nil {
		return "", fmt.Errorf("winservice: resolve install directory: %w", err)
	}
	if !within(dir, exe) {
		return "", fmt.Errorf("%w: %s is not inside %s", ErrOutsideInstallDir, exe, dir)
	}
	return exe, nil
}

// config sets this service's fields on base and keeps the rest.
func (s Service) config(base mgr.Config) mgr.Config {
	cfg := base
	cfg.DisplayName = s.DisplayName
	cfg.Description = s.Description
	cfg.StartType = mgr.StartAutomatic
	cfg.DelayedAutoStart = true
	// UpdateConfig leaves an empty account unchanged, so LocalSystem is named
	// to move a registration back to it.
	cfg.ServiceStartName = "LocalSystem"
	if s.StartType == StartManual {
		cfg.StartType = mgr.StartManual
		cfg.DelayedAutoStart = false
	}
	if s.Account != "" {
		cfg.ServiceStartName = s.Account
	}
	return cfg
}

// configure applies the settings CreateService and UpdateConfig do not carry.
func (s Service) configure(h *mgr.Service) error {
	if actions := recoveryActions(s.Recovery); actions == nil {
		if err := h.ResetRecoveryActions(); err != nil {
			return fmt.Errorf("winservice: clear recovery actions: %w", err)
		}
	} else {
		reset := int64(s.Recovery.ResetPeriod / time.Second)
		if reset < 0 || reset > math.MaxUint32 {
			return fmt.Errorf("winservice: recovery reset period %s is out of range", s.Recovery.ResetPeriod)
		}
		if err := h.SetRecoveryActions(actions, uint32(reset)); err != nil {
			return fmt.Errorf("winservice: set recovery actions: %w", err)
		}
		// A daemon that refuses to start exits cleanly with a failure code;
		// without this the SCM counts that as a stop and never recovers it.
		if err := h.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
			return fmt.Errorf("winservice: set recovery on non-crash failures: %w", err)
		}
	}

	key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		servicesKey+s.Name, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("winservice: open service registry key: %w", err)
	}
	defer func() { _ = key.Close() }()
	if len(s.Environment) == 0 {
		if err = key.DeleteValue("Environment"); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("winservice: clear service environment: %w", err)
		}
		return nil
	}
	if err = key.SetStringsValue("Environment", s.Environment); err != nil {
		return fmt.Errorf("winservice: set service environment: %w", err)
	}
	return nil
}

// recoveryActions turns r into SCM actions, or nil for no recovery. The SCM
// repeats the last action for every later failure, so a trailing NoAction is
// what caps the restarts.
func recoveryActions(r Recovery) []mgr.RecoveryAction {
	if r.RestartDelay == 0 {
		return nil
	}
	restart := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: r.RestartDelay}
	if r.MaxRestarts == 0 {
		return []mgr.RecoveryAction{restart}
	}
	actions := make([]mgr.RecoveryAction, 0, r.MaxRestarts+1)
	for range r.MaxRestarts {
		actions = append(actions, restart)
	}
	return append(actions, mgr.RecoveryAction{Type: mgr.NoAction})
}

// commandLine is the command the SCM runs, quoted the Windows way so an
// install under "Program Files" survives.
func commandLine(exe string, args []string) string {
	return windows.ComposeCommandLine(append([]string{exe}, args...))
}

func connect() (*mgr.Mgr, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, fmt.Errorf("winservice: connect to the service manager (needs an elevated prompt): %w", err)
	}
	return m, nil
}

func (s Service) withService(fn func(*mgr.Service) error) error {
	if s.Name == "" {
		return fmt.Errorf("winservice: invalid service name %q", s.Name)
	}
	m, err := connect()
	if err != nil {
		return err
	}
	defer func() { _ = m.Disconnect() }()
	h, err := m.OpenService(s.Name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return fmt.Errorf("%w: %s", ErrNotInstalled, s.Name)
	}
	if err != nil {
		return fmt.Errorf("winservice: open service %s: %w", s.Name, err)
	}
	defer func() { _ = h.Close() }()
	return fn(h)
}

func stopAndWait(h *mgr.Service) error {
	st, err := h.Query()
	if err != nil {
		return fmt.Errorf("winservice: query service: %w", err)
	}
	if State(st.State) == Stopped {
		return nil
	}
	// A service still starting cannot accept Stop yet; waiting covers both
	// that and one that stopped between the query and the control.
	if _, err = h.Control(svc.Stop); err != nil &&
		!errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) &&
		!errors.Is(err, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL) {
		return fmt.Errorf("winservice: stop service: %w", err)
	}
	return waitForState(h.Query, Stopped, StateTimeout)
}

// waitForState polls query until the service reports want, or fails once
// timeout has passed. A service that reaches Stopped while another state is
// wanted has failed to start, so that is reported at once.
func waitForState(query func() (svc.Status, error), want State, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		st, err := query()
		if err != nil {
			return fmt.Errorf("winservice: query service: %w", err)
		}
		got := State(st.State)
		switch {
		case got == want:
			return nil
		case got == Stopped:
			return errors.New("winservice: the service stopped while starting")
		case time.Now().After(deadline):
			return fmt.Errorf("winservice: timed out after %s in state %s, wanted %s", timeout, got, want)
		}
		time.Sleep(pollInterval)
	}
}

// handler adapts prepare and the run function it returns to the SCM's control
// loop.
type handler struct {
	prepare func() (func(context.Context) error, error)
	report  func(error)
}

// Execute implements svc.Handler.
func (h handler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}

	run, err := h.prepare()
	if err != nil {
		h.report(err)
		return true, 1
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: accepted}

	for {
		select {
		case err = <-done:
			// Nothing asked it to stop, so it failed; the failure code is what
			// the recovery actions act on.
			slog.Error("service run function returned before a stop was requested", "error", err)
			return true, 1
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending, WaitHint: uint32(StateTimeout / time.Millisecond)}
				cancel()
				awaitShutdown(done)
				// An operator's stop is a clean stop even if shutdown went
				// badly, so recovery never restarts what was asked to stop.
				return false, 0
			}
		}
	}
}

func awaitShutdown(done <-chan error) {
	select {
	case err := <-done:
		if err != nil {
			slog.Error("service shutdown failed", "error", err)
		}
	case <-time.After(StateTimeout):
		slog.Error("service did not shut down in time", "timeout", StateTimeout.String())
	}
}

func installedEnvironment(name string) ([]string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+name, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = key.Close() }()
	env, _, err := key.GetStringsValue("Environment")
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	return env, err
}
