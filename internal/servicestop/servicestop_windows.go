// SPDX-License-Identifier: BUSL-1.1

// Package servicestop stops a Windows service that Windows may start again by itself.
//
// After a failure Windows plans a restart, and nothing takes the plan back: not a start
// by hand, not a stop that the service takes, not removing its recovery actions. The
// restart comes when its delay is over, unless the service runs, is disabled or is
// deleted at that moment. That was measured, on Windows Server 2025 and Windows 11.
package servicestop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	pollInterval = 250 * time.Millisecond
	// lateRestart is how much later than its delay a planned restart may come.
	lateRestart = 500 * time.Millisecond
	// longestWait is what an upgrade waits for a planned restart.
	longestWait = 15 * time.Second
)

// Service is the part of [*mgr.Service] that stopping it needs.
type Service interface {
	Query() (svc.Status, error)
	Control(svc.Cmd) (svc.Status, error)
	RecoveryActions() ([]mgr.RecoveryAction, error)
}

// Now asks the service to stop and waits until it has. A restart that is planned can
// start it again afterwards.
func Now(ctx context.Context, s Service, timeout time.Duration) error {
	return stopper{service: s, started: processStart}.stop(ctx, timeout, 0)
}

// ForGood is [Now], and waits until no restart is planned any more, which it stops as
// well. It takes longer by the delay of the recovery if the service was started less than
// that ago, or if its last end was a failure, however long ago: Windows does not say
// when that was. A service that fails at every restart is stopped in between, so that is
// no error when the time is up.
func ForGood(ctx context.Context, s Service, timeout time.Duration) error {
	delay, err := restartDelay(s)
	if err != nil {
		return err
	}
	return stopper{service: s, started: processStart}.stop(ctx, timeout, delay)
}

// Upgrade is what [ForUpgrade] needs besides the service.
type Upgrade struct {
	Timeout time.Duration
	// Disable keeps Windows from starting the service, and is false for one that was
	// disabled already.
	Disable func() (bool, error)
	// Say gets one line about a wait or about the disabling.
	Say func(string)
}

// ForUpgrade is [Now], and Windows does not start the service again afterwards. For a
// restart that is planned it waits up to 15 seconds in all. If that is not enough the
// service is disabled, and whoever ends the upgrade has to put its start type back.
// A restart that came counts as a new start, after which another can be planned, so a
// delay of more than half the wait ends with a disabled service too.
func ForUpgrade(ctx context.Context, s Service, u Upgrade) error {
	delay, err := restartDelay(s)
	if err != nil {
		return err
	}
	return stopper{service: s, started: processStart, upgrade: &u}.stop(ctx, u.Timeout, delay)
}

// restartDelay is the longest one, or 0 if Windows never restarts the service.
func restartDelay(s Service) (time.Duration, error) {
	actions, err := s.RecoveryActions()
	if err != nil {
		return 0, fmt.Errorf("read the recovery actions: %w", err)
	}
	var delay time.Duration
	for _, action := range actions {
		if action.Type == mgr.ServiceRestart {
			delay = max(delay, action.Delay+lateRestart)
		}
	}
	return delay, nil
}

type stopper struct {
	service Service
	started func(process uint32) (time.Time, error)
	upgrade *Upgrade // nil waits for as long as it takes
}

// stop returns nil when the service is stopped and delay is over since the last failure
// that can have planned a restart.
//
// Windows refuses a stop while the service is not ready for one, such as right after a
// start, and forgets it. One that it takes ends one process, and a planned restart can
// come between two looks at the state. So the stop is sent again until Windows takes
// it, and again to a new process.
func (s stopper) stop(ctx context.Context, timeout, delay time.Duration) error {
	deadline := time.Now().Add(timeout)
	refused := errors.New("no stop sent")
	var (
		last    svc.Status
		asked   svc.Status // the service as it was when it took the stop
		planned time.Time  // until then a restart can come
		waits   time.Time  // since when an upgrade waits for that
	)
	for {
		now, err := s.service.Query()
		if err != nil {
			return fmt.Errorf("query service: %w", err)
		}
		if delay > 0 {
			planned = later(planned, s.plannedUntil(last, now, delay))
		}
		last = now
		overdue := time.Now().After(deadline)
		if now.State == svc.Stopped {
			left := time.Until(planned)
			if left <= 0 || overdue && s.upgrade == nil {
				return nil
			}
			if s.upgrade != nil {
				if waits.IsZero() {
					waits = time.Now()
					if left <= longestWait {
						s.upgrade.Say(fmt.Sprintf("Windows may restart the service after a failure. Waiting up to %d s for that", seconds(left)))
					}
				}
				if overdue || planned.Sub(waits) > longestWait {
					disabled, err := s.upgrade.Disable()
					if err != nil {
						return fmt.Errorf("disable the service, which Windows may restart in up to %d s: %w", seconds(left), err)
					}
					if disabled {
						s.upgrade.Say(fmt.Sprintf("Windows may restart the service in up to %d s, so it is disabled until the upgrade is done", seconds(left)))
					}
					// It can have started just before that.
					delay, planned = 0, time.Time{}
					continue
				}
			}
			refused = errors.New("it was started again")
		} else {
			if refused == nil && (now.ProcessId != asked.ProcessId || asked.State == svc.StopPending && now.State != svc.StopPending) {
				refused = errors.New("it was started again")
			}
			switch {
			case overdue && refused != nil:
				return fmt.Errorf("the service did not take a stop within %s: %w", timeout, refused)
			case overdue:
				return fmt.Errorf("the service took the stop and has not stopped within %s", timeout)
			case now.State == svc.StopPending:
				if refused == nil {
					asked.State = svc.StopPending
				}
			case refused != nil:
				if _, refused = s.service.Control(svc.Stop); refused != nil && !notReady(refused) {
					return fmt.Errorf("stop service: %w", refused)
				}
				asked = now
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func seconds(d time.Duration) int { return int((d + time.Second - 1) / time.Second) }

// notReady is whether Windows refused a stop only for now. While a service starts it says
// that the control is not valid, which was measured on Windows Server 2025.
func notReady(refused error) bool {
	return errors.Is(refused, windows.ERROR_INVALID_SERVICE_CONTROL) ||
		errors.Is(refused, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL) ||
		errors.Is(refused, windows.ERROR_SERVICE_NOT_ACTIVE)
}

// plannedUntil is when the restart can come at the latest that a failure before now
// planned, as far as this look shows one. A process that runs was started after the last
// failure.
func (s stopper) plannedUntil(last, now svc.Status, delay time.Duration) time.Time {
	switch {
	case now.State == svc.Stopped:
		if last.State != svc.Stopped && failed(now) {
			return time.Now().Add(delay)
		}
	case now.ProcessId != 0 && now.ProcessId != last.ProcessId:
		started, err := s.started(now.ProcessId)
		if err != nil { // it has ended meanwhile
			started = time.Now()
		}
		return started.Add(delay)
	}
	return time.Time{}
}

func failed(stopped svc.Status) bool {
	code := windows.Errno(stopped.Win32ExitCode)
	return code != windows.ERROR_SUCCESS && code != windows.ERROR_SERVICE_NEVER_STARTED
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func processStart(process uint32) (time.Time, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, process)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	var created, exited, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return time.Time{}, err
	}
	return time.Unix(0, created.Nanoseconds()), nil
}
