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
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/servicestop"
	"github.com/MustardSeedNetworks/roots/internal/startsign"
	"github.com/MustardSeedNetworks/roots/internal/stopreason"
	"github.com/MustardSeedNetworks/roots/pkg/redact"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

const pollInterval = 250 * time.Millisecond

// failureCode is the service's own exit code when it refused to start or stopped
// by itself. A crash and a stop that was asked for have others.
const failureCode = 1

var errStoppedStarting = errors.New("winservice: the service stopped while starting")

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
// stops while starting has refused to start, and that is reported at once with
// the reason it gave.
func (s Service) Start() error {
	return s.withService(func(h *mgr.Service) error {
		began := time.Now()
		if err := h.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			return fmt.Errorf("winservice: start service %s: %w", s.Name, err)
		}
		err := waitForState(h.Query, Running, StateTimeout)
		if errors.Is(err, errStoppedStarting) {
			if reason, readErr := stopreason.Read(s.Name); readErr == nil && reason.At.After(began) {
				return fmt.Errorf("%w at %s", err, reason)
			}
		}
		return err
	})
}

// Stop stops the service, if it is running, and waits until it has stopped and stays
// so: a restart that Windows planned after a failure comes in spite of a stop. That can
// take [Recovery.RestartDelay] longer, soon after a start or if the last end was a failure.
func (s Service) Stop() error {
	return s.withService(func(h *mgr.Service) error {
		if err := servicestop.ForGood(context.Background(), h, StateTimeout); err != nil {
			return fmt.Errorf("winservice: %w", err)
		}
		return nil
	})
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

// StopReason is why the service refused to start or stopped by itself, after the
// local time of that, for the command that shows the service's status. It is
// empty while the service is not stopped, after a stop that was asked for, and
// when the service ended without a word, as in a crash. Advice for the reason is in
// lines below it. Of a service that an upgrade has disabled it says that.
func (s Service) StopReason() (string, error) {
	var text string
	err := s.withService(func(h *mgr.Service) error {
		st, err := h.Query()
		if err != nil {
			return fmt.Errorf("winservice: query service %s: %w", s.Name, err)
		}
		held, heldErr := servicestop.Held(h)
		if heldErr != nil { // the rest of the status counts all the same
			defer func() {
				text = strings.TrimSpace(text + fmt.Sprintf("\nWhether an upgrade has disabled the service is not known: %v", heldErr))
			}()
		}
		if held != nil && State(st.State) == Stopped {
			text = heldOff(held.Installer)
			return nil
		}
		code, own := ownExitCode(st)
		if State(st.State) != Stopped || !own {
			return nil
		}
		reason, err := stopreason.Read(s.Name)
		if err != nil {
			return fmt.Errorf("winservice: read why service %s stopped: %w", s.Name, err)
		}
		// One with another code is from an earlier stop.
		if reason.Text != "" && reason.Code == code {
			text = reason.String()
		}
		return nil
	})
	return text, err
}

// heldOff names who can finish the upgrade. What an installer has begun only an installer
// ends: the updater does nothing as long as there is no newer version.
func heldOff(installer bool) string {
	again := "run the update again, or the installer if that does not help"
	if installer {
		again = "run the installer again"
	}
	return "An upgrade has disabled the service until it is done. " +
		"If no upgrade is running any more, it was cut off: " + again
}

// ownExitCode is the code the service itself ended with, unless Windows has one of
// its own for it, as after a crash or before the first start.
func ownExitCode(st svc.Status) (code uint32, own bool) {
	switch windows.Errno(st.Win32ExitCode) {
	case windows.ERROR_SUCCESS:
		return 0, true
	case windows.ERROR_SERVICE_SPECIFIC_ERROR:
		return st.ServiceSpecificExitCode, true
	}
	return 0, false
}

// Uninstall stops the service and removes its registration, its event log source, what it
// said about its start and the record of settings that an unfinished update keeps for it.
// Data the service wrote is left in place.
func (s Service) Uninstall() error {
	err := s.withService(func(h *mgr.Service) error {
		if err := servicestop.Now(context.Background(), h, StateTimeout); err != nil {
			return fmt.Errorf("winservice: %w", err)
		}
		if err := h.Delete(); err != nil {
			return fmt.Errorf("winservice: remove service %s: %w", s.Name, err)
		}
		// Windows starts it no more from here on, but could have just before.
		if err := servicestop.Now(context.Background(), h, StateTimeout); err != nil {
			return fmt.Errorf("winservice: removed service %s: %w", s.Name, err)
		}
		_ = eventlog.Remove(s.Name)
		// Without the lock for how it starts: nobody can disable a service that is removed.
		return errors.Join(keptsettings.Drop(s.Name), keptsettings.DropHeldOff(s.Name), s.dropStart())
	})
	if errors.Is(err, ErrNotInstalled) {
		// An update that was cut off, or a removal by other means, can have left the
		// records alone. Callers take ErrNotInstalled for done, so one that stays is
		// another error.
		if dropErr := errors.Join(keptsettings.Drop(s.Name), s.dropStart()); dropErr != nil {
			return fmt.Errorf("winservice: remove the records of %s: %w", s.Name, dropErr)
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

// dropStart forgets what the service said about its start. A record of changed data that
// stayed would count against the next installation.
func (s Service) dropStart() error {
	return errors.Join(keptsettings.DropDataChanged(s.Name), keptsettings.DropSign(s.Name))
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
// yet, with what [securedir.RepairAdvice] says about it. [Service.Start] and
// [Service.StopReason] show it from the service's key in the registry. Every
// local user can read both places, so what [redact.Cause] knows as a secret is
// removed, and an error must hold no other. prepare returns the
// function that serves until its context is cancelled by a stop or shutdown
// request.
//
// If that function returns before a stop was requested, the service stops
// with a failure exit code, which is what lets [Recovery] restart it, and its
// error is kept for [Service.StopReason]. The next start that succeeds drops it. An
// error marked with [NeedsOperator], from prepare or from that function, is in the
// event log as well, and the service stops without a failure code: the SCM would
// start it again otherwise.
func (s Service) Run(prepare func() (run func(context.Context) error, err error)) error {
	inService, err := svc.IsWindowsService()
	if err != nil {
		return fmt.Errorf("winservice: detect service session: %w", err)
	}
	if !inService {
		return ErrNotService
	}
	startsign.Begin(s.Name)
	return svc.Run(s.Name, handler{
		prepare: prepare, refused: s.reportRefusal, started: s.forgetStopReason, ended: s.keepEnd,
		asked: s.forgetStopReason,
	})
}

func staysStopped(err error) bool {
	_, ok := errors.AsType[needsOperator](err)
	return ok
}

// failure is what Execute returns for a service that ended with err. The SCM
// recovers one that stopped with another code than 0.
func failure(err error) (serviceSpecific bool, code uint32) {
	if staysStopped(err) {
		return false, 0
	}
	return true, failureCode
}

func (s Service) reportRefusal(cause error) {
	s.reportEvent(s.keepStopReason("refused to start", cause))
}

func (s Service) keepEnd(cause error) {
	if cause == nil {
		cause = errors.New("it gave no reason")
	}
	message := s.keepStopReason("stopped by itself", cause)
	if staysStopped(cause) {
		s.reportEvent(message)
	}
}

func (s Service) reportEvent(message string) {
	log, err := eventlog.Open(s.Name)
	if err != nil {
		return
	}
	defer func() { _ = log.Close() }()
	_ = log.Error(1, s.Name+" "+message)
}

// keepStopReason keeps how and why the service ended, and returns the text for the
// event log. It and forgetStopReason only log what goes wrong: the service must start
// and stop without them. The event says it too, since a refusal can come before the
// product has a log.
func (s Service) keepStopReason(how string, cause error) string {
	if staysStopped(cause) {
		how += ", and stays stopped"
	}
	message := how + ": " + redact.Cause(cause.Error())
	// Advice holds paths only, and the redactor can take the digits in a name for a
	// card number, which would give a wrong command.
	advice := securedir.RepairAdvice(cause)
	_, code := failure(cause)
	err := stopreason.Store(s.Name, stopreason.Reason{At: time.Now(), Code: code, Text: stopreason.Text(message, advice)})
	if advice != "" {
		message += "\n" + advice
	}
	if err != nil {
		// An older one must not pass for this stop's.
		err = errors.Join(err, stopreason.Clear(s.Name))
		slog.Warn("the reason of the stop could not be kept", "error", err)
		message += "\nThe commands of the service cannot show this: " + err.Error()
	}
	return message
}

func (s Service) forgetStopReason() {
	if err := stopreason.Clear(s.Name); err != nil {
		slog.Warn("the reason of an earlier stop could not be removed", "error", err)
	}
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
		return nil, fmt.Errorf("winservice: connect to the service manager (needs PowerShell as administrator): %w", err)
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
			return errStoppedStarting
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
	// refused gets why prepare failed, and ended what run returned with before a
	// stop was asked for. started is called in between, when prepare succeeded, and
	// asked instead of ended after a stop that was asked for.
	refused, ended func(error)
	started, asked func()
}

// Execute implements svc.Handler.
func (h handler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}

	run, err := h.prepare()
	if err != nil {
		h.refused(err)
		return failure(err)
	}

	h.started()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: accepted}

	for {
		select {
		case err = <-done:
			// Nothing asked it to stop, so it failed.
			slog.Error("service run function returned before a stop was requested", "error", err)
			h.ended(err)
			return failure(err)
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending, WaitHint: uint32(StateTimeout / time.Millisecond)}
				cancel()
				awaitShutdown(done)
				h.asked()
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
