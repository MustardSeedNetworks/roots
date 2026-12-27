// SPDX-License-Identifier: BUSL-1.1

package servicestop

import (
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const lockTimeout = 30 * time.Second

// ErrBusy is a lock that another program has held for all of the wait.
var ErrBusy = errors.New("another program is at it")

// ErrInstallerRuns is an installer that has the service disabled and is not done.
var ErrInstallerRuns = errors.New("an installer has disabled the service, and Windows Installer is at work")

// locked runs do while no other process is in it for that service. The updater and the
// installer change the start type and the record of it together, so neither sees one
// without the other.
func locked(service string, do func() error) error {
	return exclusive("start-"+service, lockTimeout, do)
}

// Upgrading runs do while no other step of an upgrade of that service runs. It waits up to
// patience for one, and says whether it came to do. The lock is not the one for how the
// service starts, which a step takes as well and an updater waits for.
func Upgrading(service string, patience time.Duration, do func() error) (ran bool, err error) {
	err = exclusive("upgrade-"+service, patience, func() error { ran = true; return do() })
	return ran, err
}

// exclusive runs do while no other process is in it under that name.
//
// Anybody signed in can make a mutex of that name first. One that is not the
// administrators' is not waited for, or it could stop every update. Then a look
// at [InstallerRuns] is all that keeps an updater away from an installer.
func exclusive(name string, patience time.Duration, do func() error) (err error) {
	runtime.LockOSThread() // which a mutex belongs to
	defer runtime.UnlockOSThread()
	handle, err := openLock(name)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_INVALID_HANDLE) {
		return do()
	}
	if handle == 0 {
		return fmt.Errorf("lock %s: %w", name, err)
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(handle)) }()
	if !administrators(handle) {
		return do()
	}
	event, err := windows.WaitForSingleObject(handle, uint32(min(max(patience.Milliseconds(), 0), windows.INFINITE-1)))
	if err != nil {
		return fmt.Errorf("lock %s: %w", name, err)
	}
	if event != windows.WAIT_OBJECT_0 && event != windows.WAIT_ABANDONED {
		return fmt.Errorf("lock %s: %w, for %s now", name, ErrBusy, patience)
	}
	defer func() { err = errors.Join(err, windows.ReleaseMutex(handle)) }()
	return do()
}

// openLock returns a handle also with an error that says that the mutex was there.
func openLock(name string) (windows.Handle, error) {
	path, err := windows.UTF16PtrFromString(`Global\MustardSeedNetworks-` + name)
	if err != nil {
		return 0, err
	}
	descriptor, err := windows.SecurityDescriptorFromString("O:BAD:P(A;;GA;;;SY)(A;;GA;;;BA)")
	if err != nil {
		return 0, err
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	return windows.CreateMutex(&attributes, false, path)
}

func administrators(mutex windows.Handle) bool {
	descriptor, err := windows.GetSecurityInfo(mutex, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := descriptor.Owner()
	return err == nil && owner.IsWellKnown(windows.WinBuiltinAdministratorsSid)
}

// InstallerRuns is whether Windows Installer is changing a program, any one. It takes no
// request to stop then, by which Microsoft's page on the _MSIExecute mutex tells it. Unlike
// a look at the mutex, that is never in the way of an installer that is just starting.
func InstallerRuns() (runs bool, err error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, fmt.Errorf("connect to the service manager: %w", err)
	}
	defer func() { err = errors.Join(err, windows.CloseServiceHandle(manager)) }()
	name, err := windows.UTF16PtrFromString("msiserver")
	if err != nil {
		return false, err
	}
	service, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open Windows Installer's service: %w", err)
	}
	defer func() { err = errors.Join(err, windows.CloseServiceHandle(service)) }()
	var status windows.SERVICE_STATUS
	if err = windows.QueryServiceStatus(service, &status); err != nil {
		return false, fmt.Errorf("query Windows Installer's service: %w", err)
	}
	return status.CurrentState != windows.SERVICE_STOPPED && status.ControlsAccepted&windows.SERVICE_ACCEPT_STOP == 0, nil
}
