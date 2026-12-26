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

const (
	lockTimeout = 30 * time.Second
	// installerPatience is for Windows Installer to say that it is done, which can be a
	// moment after the installer that the updater waited for has ended.
	installerPatience = 10 * time.Second
)

// ErrInstallerRuns is an installer that has the service disabled and is not done.
var ErrInstallerRuns = errors.New("an installer has disabled the service, and Windows Installer is at work")

// locked runs do while no other process is in it for that service. The updater and the
// installer change the start type and the record of it together, so neither sees one
// without the other.
//
// Anybody signed in can make a mutex of that name first. One that is not the
// administrators' is not waited for, or it could stop every update.
func locked(service string, do func() error) (err error) {
	name, err := windows.UTF16PtrFromString(`Global\MustardSeedNetworks-start-` + service)
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString("O:BAD:P(A;;GA;;;SY)(A;;GA;;;BA)")
	if err != nil {
		return err
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	runtime.LockOSThread() // which a mutex belongs to
	defer runtime.UnlockOSThread()
	handle, err := windows.CreateMutex(&attributes, false, name)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_INVALID_HANDLE) {
		return do()
	}
	if handle == 0 {
		return fmt.Errorf("lock how service %s starts: %w", service, err)
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(handle)) }()
	if !administrators(handle) {
		return do()
	}
	event, err := windows.WaitForSingleObject(handle, uint32(lockTimeout/time.Millisecond))
	if err != nil {
		return fmt.Errorf("lock how service %s starts: %w", service, err)
	}
	if event != windows.WAIT_OBJECT_0 && event != windows.WAIT_ABANDONED {
		return fmt.Errorf("another program has been changing how service %s starts for %s", service, lockTimeout)
	}
	defer func() { err = errors.Join(err, windows.ReleaseMutex(handle)) }()
	return do()
}

func administrators(mutex windows.Handle) bool {
	descriptor, err := windows.GetSecurityInfo(mutex, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := descriptor.Owner()
	return err == nil && owner.IsWellKnown(windows.WinBuiltinAdministratorsSid)
}

// installerRuns is whether Windows Installer is changing a program, any one. It takes no
// request to stop then, by which Microsoft's page on the _MSIExecute mutex tells it. Unlike
// a look at the mutex, that is never in the way of an installer that is just starting.
func installerRuns() (runs bool, err error) {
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
