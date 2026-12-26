// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/pkg/winservice"
)

// openStatus opens the service to ask for its status and for nothing else.
func openStatus(name string) (func() (serviceStatus, error), func(), error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to the service manager: %w", err)
	}
	defer func() { _ = windows.CloseServiceHandle(manager) }()
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, nil, err
	}
	handle, err := windows.OpenService(manager, wide, windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil, nil, winservice.ErrNotInstalled
	}
	if err != nil {
		return nil, nil, fmt.Errorf("open service %s: %w", name, err)
	}
	service := &mgr.Service{Name: name, Handle: handle}
	query := func() (serviceStatus, error) {
		st, queryErr := service.Query()
		if queryErr != nil {
			return serviceStatus{}, fmt.Errorf("query service %s: %w", name, queryErr)
		}
		code := st.Win32ExitCode
		if code == uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR) {
			code = st.ServiceSpecificExitCode
		}
		return serviceStatus{State: winservice.State(st.State), PID: int(st.ProcessId), ExitCode: code}, nil
	}
	return query, func() { _ = service.Close() }, nil
}
