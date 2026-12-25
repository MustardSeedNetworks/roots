// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/pkg/winservice"
)

var (
	advapi32          = windows.NewLazySystemDLL("advapi32.dll")
	procOpenEventLog  = advapi32.NewProc("OpenEventLogW")
	procReadEventLog  = advapi32.NewProc("ReadEventLogW")
	procCloseEventLog = advapi32.NewProc("CloseEventLog")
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

const (
	eventlogSequentialRead = 0x1
	eventlogBackwardsRead  = 0x8
	// eventlogBuffer is the most ReadEventLog fills, which holds any record.
	eventlogBuffer = 0x7ffff
)

// newestEntry is the newest entry of source in the Application event log, unless
// it is from before since. Without one the message is empty.
func newestEntry(source string, since time.Time) (time.Time, string, error) {
	name, err := windows.UTF16PtrFromString("Application")
	if err != nil {
		return time.Time{}, "", err
	}
	handle, _, callErr := procOpenEventLog.Call(0, uintptr(unsafe.Pointer(name)))
	if handle == 0 {
		return time.Time{}, "", callErr
	}
	defer func() { _, _, _ = procCloseEventLog.Call(handle) }()
	buf := make([]byte, eventlogBuffer)
	for {
		var read, needed uint32
		ok, _, readErr := procReadEventLog.Call(handle, eventlogSequentialRead|eventlogBackwardsRead, 0,
			uintptr(unsafe.Pointer(&buf[0])), eventlogBuffer,
			uintptr(unsafe.Pointer(&read)), uintptr(unsafe.Pointer(&needed)))
		if ok == 0 {
			if errors.Is(readErr, windows.ERROR_HANDLE_EOF) {
				return time.Time{}, "", nil
			}
			return time.Time{}, "", readErr
		}
		for rest := buf[:read]; ; {
			entry, size := parseEntry(rest)
			if size == 0 {
				break
			}
			if entry.at.Before(since) {
				return time.Time{}, "", nil
			}
			if strings.EqualFold(entry.source, source) {
				return entry.at, entry.message, nil
			}
			rest = rest[size:]
		}
	}
}

type logEntry struct {
	at              time.Time
	source, message string
}

// The parts of an EVENTLOGRECORD that are read, by their offset.
const (
	entryTime      = 12
	entryStrings   = 26
	entryStringsAt = 36
	entrySource    = 56
)

// parseEntry reads the first record in buf and says how long it is, which is 0 at
// the end.
func parseEntry(buf []byte) (logEntry, int) {
	if len(buf) < entrySource {
		return logEntry{}, 0
	}
	size := int(binary.LittleEndian.Uint32(buf))
	if size < entrySource || size > len(buf) {
		return logEntry{}, 0
	}
	record := buf[:size]
	entry := logEntry{at: time.Unix(int64(binary.LittleEndian.Uint32(record[entryTime:])), 0)}
	entry.source, _ = wideString(record[entrySource:])
	var parts []string
	next := int(binary.LittleEndian.Uint32(record[entryStringsAt:]))
	for range binary.LittleEndian.Uint16(record[entryStrings:]) {
		if next < entrySource || next >= size {
			break
		}
		part, length := wideString(record[next:])
		parts, next = append(parts, part), next+length
	}
	entry.message = strings.Join(parts, " ")
	return entry, size
}

// wideString reads up to the first zero and says how many bytes that took.
func wideString(buf []byte) (string, int) {
	var units []uint16
	for i := 0; i+1 < len(buf); i += 2 {
		unit := binary.LittleEndian.Uint16(buf[i:])
		if unit == 0 {
			return windows.UTF16ToString(units), i + 2
		}
		units = append(units, unit)
	}
	return windows.UTF16ToString(units), len(buf)
}
