// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/winpath"
)

// processes are the running programs whose path want accepts. One that this
// program may not look at, as the system's own are, is left out.
func processes(want func(path string) bool) ([]process, error) {
	ids := make([]uint32, 1024)
	for {
		var used uint32
		if err := windows.EnumProcesses(ids, &used); err != nil {
			return nil, err
		}
		if count := int(used) / int(unsafe.Sizeof(ids[0])); count < len(ids) {
			ids = ids[:count]
			break
		}
		ids = make([]uint32, 2*len(ids))
	}
	var found []process
	for _, id := range ids {
		if path, err := programOf(id); err == nil && want(path) {
			found = append(found, process{id: id, path: path})
		}
	}
	return found, nil
}

func programOf(id uint32) (string, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, id)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	size := uint32(windows.MAX_LONG_PATH)
	name := make([]uint16, size)
	if err = windows.QueryFullProcessImageName(handle, 0, &name[0], &size); err != nil {
		return "", err
	}
	return winpath.Plain(windows.UTF16ToString(name[:size])), nil
}

// isUpdating is whether the product's own update is running, which stops the
// service and waits for the installer. An update that was cut off has no process,
// so nothing of an earlier one is taken for it.
func isUpdating(serviceCommand string) (bool, error) {
	command, err := windows.DecomposeCommandLine(serviceCommand)
	if err != nil {
		return false, err
	}
	if len(command) == 0 {
		return false, errors.New("the service has no program")
	}
	running, err := processes(runsProduct(command[0]))
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(running, func(p process) bool {
		update, err := isUpdate(p)
		return update || err != nil
	}), nil
}

// isUpdate is an error only for a program that still runs.
func isUpdate(p process) (bool, error) {
	arguments, err := argumentsOf(p.id)
	if path, goneErr := programOf(p.id); goneErr != nil || path != p.path {
		err = nil
	}
	return slices.Contains(arguments, "update"), err
}

// kill ends p, if it is still the same program, and waits until it is gone.
func kill(p process) error {
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, p.id)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil // it has ended
	}
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	// Its number cannot become another's while the handle is open.
	path, err := programOf(p.id)
	if err == nil {
		if path != p.path {
			return nil
		}
		err = windows.TerminateProcess(handle, 1)
	}
	// One that is just ending refuses both, so an error counts only if it stays.
	if event, waitErr := windows.WaitForSingleObject(handle, uint32(endTimeout/time.Millisecond)); waitErr != nil || event != windows.WAIT_OBJECT_0 {
		return errors.Join(err, waitErr, fmt.Errorf("it has not ended within %s", endTimeout))
	}
	return nil
}

// inUse is whether somebody has the file open, so that it cannot be replaced.
func inUse(path string) bool {
	err := tryOpen(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0)
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// isStarted asks for the right to write, which Windows refuses while a program runs from
// the file or is being started from it. Reading alone is never refused then. Everything
// is shared, but whoever starts the program in the instant of the look is told that the file
// is in use, because Windows wants nobody to have it open for writing then. The look has to
// stay: nothing else shows a copy that is just being started, and it would run on.
func isStarted(path string) bool {
	err := tryOpen(path, windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}

func tryOpen(path string, access, share uint32) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	return windows.CloseHandle(handle)
}

// argumentsOf is what the process was started with, without its own name.
func argumentsOf(id uint32) ([]string, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	var size uint32
	_ = windows.NtQueryInformationProcess(handle, windows.ProcessCommandLineInformation, nil, 0, &size)
	if size < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) {
		return nil, errors.New("the process has no command line")
	}
	buffer := make([]uint64, size/8+1) // aligned for the pointer in it
	err = windows.NtQueryInformationProcess(handle, windows.ProcessCommandLineInformation,
		unsafe.Pointer(&buffer[0]), size, &size)
	if err != nil {
		return nil, err
	}
	command, err := windows.DecomposeCommandLine((*windows.NTUnicodeString)(unsafe.Pointer(&buffer[0])).String())
	if err != nil {
		return nil, err
	}
	if len(command) == 0 {
		return nil, errors.New("the process has no command line")
	}
	return command[1:], nil
}
