// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/servicestop"
)

// settingNames are the values of a service's registry key that are kept.
var settingNames = []string{
	environment, "FailureActions", "FailureActionsOnNonCrashFailures", "FailureCommand",
	"RebootMessage", delayedStart,
}

const (
	servicesKey = `SYSTEM\CurrentControlSet\Services\`
	// startTimeout is the time that a service gets to finish its start.
	startTimeout = time.Minute
	// endTimeout is for Windows to end a process.
	endTimeout = 15 * time.Second
)

// stopTimeout is the service's time to stop by itself.
var stopTimeout = time.Minute

var (
	advapi32           = windows.NewLazySystemDLL("advapi32.dll")
	procRegSetValueExW = advapi32.NewProc("RegSetValueExW")
)

// windowsHost is the service by that name, and service nil if there is none.
type windowsHost struct {
	name string
	svc  *mgr.Service
}

func withHost(name string, do func(host) error) error {
	return openHost(name, func(h windowsHost) error { return do(h) })
}

func openHost(name string, do func(windowsHost) error) error {
	manager, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager: %w", err)
	}
	defer func() { _ = manager.Disconnect() }()
	service, err := manager.OpenService(name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return do(windowsHost{name: name})
	}
	if err != nil {
		return fmt.Errorf("open service %s: %w", name, err)
	}
	defer service.Close()
	return do(windowsHost{name: name, svc: service})
}

// stepPatience is longer than [SettleLeft] can take, which is 4:15 minutes at most:
// startTimeout, twice stopTimeout, endTimeout, and twice the 30 seconds for the lock on
// how the service starts. If somebody has set a restart since, however late, the stop waits
// for one no longer than stopTimeout, and then as long again for the last one to stop.
const stepPatience = 5 * time.Minute

// inUpgrade runs a step of the installer once [SettleLeft] is done, which does not begin
// while Windows Installer is at work. An installation never fails because of that wait.
func inUpgrade(service string, out io.Writer, step func() error) error {
	ran, err := servicestop.Upgrading(service, stepPatience, step)
	if ran {
		return err
	}
	_, _ = fmt.Fprintf(out, "An update may still be setting how the service was before. Going on without waiting for it: %v\n", err)
	return step()
}

// SettleLeft is the last step of an upgrade that was cut off just before it, for the
// updater's run after the computer has started. Until somebody runs the installer again,
// a service that did not run before starts with the computer and has no recovery.
func SettleLeft(service string, out io.Writer) error {
	return settleLeft(service, func(h host) error { return settle(h, out) })
}

// settleLeft leaves everything to an installer that is at work: it goes by the notes, and
// settles the service itself. The service is opened under the lock, because an installer
// makes it anew.
func settleLeft(service string, settle func(host) error) error {
	ran, err := servicestop.Upgrading(service, 0, func() error {
		if runs, err := servicestop.InstallerRuns(); err != nil || runs {
			return err
		}
		// The run after a start comes again and again. By then somebody can have cut off
		// an installer and set the service themselves.
		if now, err := keptsettings.NotedNow(service); err != nil || now {
			return err
		}
		return withHost(service, func(h host) error {
			n, err := h.readNotes()
			if err != nil || n == nil || n.Stage != stageWritten {
				return err
			}
			return settle(h)
		})
	})
	if !ran && errors.Is(err, servicestop.ErrBusy) {
		return nil
	}
	return err
}

// LeftUpgrade is whether [SettleLeft] has something to do for service, once no installer is at
// work. It only reads.
func LeftUpgrade(service string) bool {
	n, err := windowsHost{name: service}.readNotes()
	if err != nil || n == nil || n.Stage != stageWritten {
		return false
	}
	now, err := keptsettings.NotedNow(service)
	return err == nil && !now
}

func (h windowsHost) readNotes() (*notes, error) {
	data, err := keptsettings.Noted(h.name)
	if err == nil && data == nil {
		return nil, nil
	}
	var n notes
	if err == nil && (json.Unmarshal(data, &n) != nil || !slices.Contains([]stage{stageNoted, stageRestored, stageWritten, stageSettled}, n.Stage)) {
		err = errors.New("the value is damaged") // more could show what is in it
	}
	if err != nil {
		return nil, fmt.Errorf("an earlier install that was not finished left them in %s (%w). "+
			"Delete that value in the registry editor and run the installer again: "+
			"it then goes by the settings that the service has now", keptsettings.NotedAt(h.name), err)
	}
	return &n, nil
}

func (h windowsHost) writeNotes(n notes) error {
	data, err := json.Marshal(n)
	if err != nil {
		return err
	}
	return keptsettings.Note(h.name, data)
}

func (h windowsHost) dropNotes() error { return keptsettings.DropNoted(h.name) }

func (h windowsHost) leaveStopped() error { return keptsettings.LeaveStopped(h.name) }

func (h windowsHost) dropStopped() error { return keptsettings.DropStopped(h.name) }

func (h windowsHost) service() (*serviceState, error) {
	if h.svc == nil {
		return nil, nil
	}
	config, err := h.svc.Config()
	if err != nil {
		return nil, err
	}
	state := serviceState{Settings: settings{}, Start: startType(config.StartType)}
	held, err := servicestop.Held(h.svc)
	if err != nil {
		return nil, fmt.Errorf("read whether an upgrade has disabled it: %w", err)
	}
	if held != nil {
		state.Start = startType(held.Type)
	}
	status, statusErr := h.svc.Query()
	updating, updatingErr := isUpdating(config.BinaryPathName)
	onPurpose, err := servicestop.OnPurpose(h.name, status, uint32(state.Start))
	if err != nil {
		return nil, fmt.Errorf("read whether an upgrade left it stopped: %w", err)
	}
	// One whose state cannot be read, or that an upgrade has stopped, would run by now.
	state.Running = statusErr != nil || updatingErr != nil || updating || held != nil || !onPurpose
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+h.name, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer key.Close()
	for _, name := range settingNames {
		size, kind, err := key.GetValue(name, nil)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		data := make([]byte, size)
		if size > 0 {
			if size, _, err = key.GetValue(name, data); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		state.Settings[name] = value{Kind: kind, Data: data[:size]}
	}
	if held != nil && held.Delayed {
		state.Settings[delayedStart] = value{Kind: registry.DWORD, Data: []byte{1, 0, 0, 0}} // disabling it can drop that
	}
	if state.Settings[delayedStart].number() == 0 {
		delete(state.Settings, delayedStart) // Windows writes a 0 where there was none
	}
	return &state, nil
}

// apply tells the service manager first, which goes by its own copy until the
// computer is started again, and then writes the values as they were noted.
func (h windowsHost) apply(s settings) error {
	if err := h.setRecovery(s); err != nil {
		return err
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+h.name, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	for _, name := range settingNames {
		v, ok := s[name]
		if ok {
			err = setValue(key, name, v)
		} else if err = key.DeleteValue(name); errors.Is(err, registry.ErrNotExist) {
			err = nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return keptsettings.FlushService(h.name)
}

// setValue is for any kind of value, which the registry package has no function for.
func setValue(key registry.Key, name string, v value) error {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	var data *byte
	if len(v.Data) > 0 {
		data = &v.Data[0]
	}
	code, _, _ := procRegSetValueExW.Call(uintptr(key), uintptr(unsafe.Pointer(path)), 0, uintptr(v.Kind),
		uintptr(unsafe.Pointer(data)), uintptr(len(v.Data)))
	if code != 0 {
		return windows.Errno(code)
	}
	return nil
}

func (h windowsHost) setRecovery(s settings) error {
	reset, actions, err := parseRecovery(s["FailureActions"].Data)
	if err != nil {
		return err
	}
	if len(actions) == 0 {
		err = h.svc.ResetRecoveryActions()
	} else {
		err = h.setActions(actions, reset)
	}
	if err != nil {
		return fmt.Errorf("recovery actions: %w", err)
	}
	if err = h.svc.SetRebootMessage(s["RebootMessage"].text()); err != nil {
		return fmt.Errorf("message before a restart: %w", err)
	}
	if err = h.svc.SetRecoveryCommand(s["FailureCommand"].text()); err != nil {
		return fmt.Errorf("recovery command: %w", err)
	}
	if err = h.svc.SetRecoveryActionsOnNonCrashFailures(s["FailureActionsOnNonCrashFailures"].number() != 0); err != nil {
		return fmt.Errorf("recovery after a refusal: %w", err)
	}
	return nil
}

// setActions has the right to restart the computer while it sets an action that
// does, which Windows asks for.
func (h windowsHost) setActions(actions []mgr.RecoveryAction, reset uint32) (err error) {
	if slices.ContainsFunc(actions, func(a mgr.RecoveryAction) bool { return a.Type == mgr.ComputerReboot }) {
		if err = allowShutdown(true); err != nil {
			return fmt.Errorf("turn on the right to restart the computer: %w", err)
		}
		defer func() { err = errors.Join(err, allowShutdown(false)) }()
	}
	err = h.svc.SetRecoveryActions(actions, reset)
	if errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
		// Turning on a right that the account does not have is no error to Windows.
		return fmt.Errorf("this account may not restart the computer, which one of them does: %w", err)
	}
	return err
}

func allowShutdown(on bool) error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	name, err := windows.UTF16PtrFromString("SeShutdownPrivilege")
	if err != nil {
		return err
	}
	rights := windows.Tokenprivileges{PrivilegeCount: 1}
	if on {
		rights.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	}
	if err = windows.LookupPrivilegeValue(nil, name, &rights.Privileges[0].Luid); err != nil {
		return err
	}
	return windows.AdjustTokenPrivileges(token, false, &rights, 0, nil, nil)
}

// recoveryHeader is what SERVICE_FAILURE_ACTIONS looks like in the registry: the
// reset period, two texts that are values of their own, the number of actions, and
// where they were. Each action is its type and its delay in milliseconds.
const (
	recoveryHeader = 20
	recoveryAction = 8
)

func parseRecovery(data []byte) (reset uint32, actions []mgr.RecoveryAction, err error) {
	if len(data) == 0 {
		return 0, nil, nil
	}
	if len(data) < recoveryHeader {
		return 0, nil, errors.New("the recovery actions are damaged")
	}
	count, rest := binary.LittleEndian.Uint32(data[12:]), data[recoveryHeader:]
	if uint64(count)*recoveryAction > uint64(len(rest)) {
		return 0, nil, errors.New("the recovery actions are damaged")
	}
	for i := range count {
		action := rest[i*recoveryAction:]
		actions = append(actions, mgr.RecoveryAction{
			Type:  int(binary.LittleEndian.Uint32(action)),
			Delay: time.Duration(binary.LittleEndian.Uint32(action[4:])) * time.Millisecond,
		})
	}
	return binary.LittleEndian.Uint32(data), actions, nil
}

// text is that of a REG_SZ or REG_EXPAND_SZ, and nothing in it is expanded.
func (v value) text() string {
	units := make([]uint16, len(v.Data)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(v.Data[2*i:])
	}
	return windows.UTF16ToString(units)
}

func (h windowsHost) setStart(s startType, delayed bool) error {
	if h.svc == nil {
		return windows.ERROR_SERVICE_DOES_NOT_EXIST
	}
	return servicestop.SetStart(h.svc, uint32(s), delayed)
}

// start returns when the service runs: one that Windows has started can still refuse.
func (h windowsHost) start() error {
	if err := h.svc.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	return h.wait(startTimeout, func(now svc.State) (bool, error) {
		if now == svc.Stopped {
			return false, errors.New("it stopped while it was starting, see the event log")
		}
		return now == svc.Running, nil
	})
}

// stop lets a service that is starting finish that first: it takes no request until
// then, and could be in the middle of work on its data.
func (h windowsHost) stop() error {
	return h.stopWith(func() error { return servicestop.ForGood(context.Background(), h.svc, stopTimeout) })
}

func (h windowsHost) stopForUpgrade(out io.Writer) error {
	return h.stopWith(func() error {
		disable := func() (bool, error) { return servicestop.Disable(h.svc, true) }
		held, err := servicestop.Held(h.svc)
		if held != nil {
			_, err = disable() // it can be the updater's, which could end that meanwhile
		}
		if err != nil {
			return err
		}
		return servicestop.ForUpgrade(context.Background(), h.svc, servicestop.Upgrade{
			Timeout: stopTimeout,
			Disable: disable,
			Say:     func(line string) { _, _ = fmt.Fprintln(out, line) },
		})
	})
}

func (h windowsHost) heldOff() (bool, error) {
	if h.svc == nil {
		return false, nil
	}
	held, err := servicestop.Held(h.svc)
	return held != nil, err
}

func (h windowsHost) tidyHeldOff() error {
	if h.svc == nil {
		return nil
	}
	return servicestop.Tidy(h.svc)
}

// dropHeldOff needs no lock: the service is gone, so nobody can disable it. Should an
// updater have been about to, its record counts for no other service, unless that one is
// disabled before the next run looks.
func (h windowsHost) dropHeldOff() error { return keptsettings.DropHeldOff(h.name) }

func (h windowsHost) stopWith(ask func() error) error {
	if h.svc == nil {
		return nil
	}
	err := h.wait(startTimeout, func(now svc.State) (bool, error) { return now != svc.StartPending, nil })
	if err == nil {
		err = ask()
	}
	if err == nil {
		return nil
	}
	if endErr := h.end(); endErr != nil {
		return errors.Join(err, endErr)
	}
	return nil
}

func (h windowsHost) waitStopped() error {
	return h.wait(endTimeout, func(now svc.State) (bool, error) { return now == svc.Stopped, nil })
}

// wait asks about the service's state until done says so.
func (h windowsHost) wait(timeout time.Duration, done func(now svc.State) (bool, error)) error {
	for deadline := time.Now().Add(timeout); ; time.Sleep(200 * time.Millisecond) {
		status, err := h.svc.Query()
		if err != nil {
			return err
		}
		if ok, err := done(status.State); ok || err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("it neither started nor stopped within %s", timeout)
		}
	}
}

// end ends the service's process. Windows would start the service again by its
// recovery actions, but not one that is disabled.
func (h windowsHost) end() error {
	if _, err := servicestop.Disable(h.svc, true); err != nil {
		return err
	}
	status, err := h.svc.Query()
	if err != nil || status.State == svc.Stopped {
		return err
	}
	process, err := os.FindProcess(int(status.ProcessId))
	if err != nil {
		return err
	}
	defer func() { _ = process.Release() }()
	// The process is held now, so its number cannot become another's. It is the
	// service's if the service still has it.
	if again, queryErr := h.svc.Query(); queryErr != nil || again.ProcessId != status.ProcessId {
		return errors.Join(queryErr, h.waitStopped())
	}
	if err = process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("end the service's process: %w", err)
	}
	return h.waitStopped()
}
