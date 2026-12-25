// SPDX-License-Identifier: BUSL-1.1

package hostservice

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"github.com/MustardSeedNetworks/roots/internal/winpath"
)

func (s Service) checkByHand(h ByHand) error {
	if s.Name == "" {
		return errors.New("hostservice: Service needs its Windows name")
	}
	if !s.besideInstalled() {
		return nil
	}
	for _, used := range h.Used {
		if used == "" {
			continue
		}
		for _, folder := range h.Service {
			ours, err := inFolder(used, folder)
			if err == nil && !ours {
				continue
			}
			what := fmt.Sprintf("%s belongs to the installed service %s", used, s.Name)
			if !ours {
				what = fmt.Sprintf("cannot tell whether %s belongs to the installed service %s (%v)", used, s.Name, err)
			}
			return &byHandError{fmt.Sprintf("%s. Nothing was changed. Start the service from PowerShell as "+
				"administrator: Start-Service %s. To run it by hand beside the service, give it folders of its own: %s",
				what, s.Name, h.Own)}
		}
	}
	return nil
}

type byHandError struct{ message string }

func (e *byHandError) Error() string { return e.message }
func (e *byHandError) Unwrap() error { return ErrServiceFolder }

// besideInstalled reports whether the service is installed and is not this process.
func (s Service) besideInstalled() bool {
	status, err := queryService(s.Name)
	return beside(status, err, windows.GetCurrentProcessId(), func() bool {
		started, startedErr := svc.IsWindowsService()
		return startedErr == nil && started
	})
}

// beside judges what the service manager answered to the process called self. It
// says which process the service is, but only once that process has reported to it.
// Before that, and wherever its answer is not clear, a process that it started
// counts as the service: a service that refuses itself is worse than a hand start
// that is let through.
func beside(status windows.SERVICE_STATUS_PROCESS, err error, self uint32, startedAsService func() bool) bool {
	switch {
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		return false
	case err == nil && status.ProcessId != 0:
		return status.ProcessId != self
	case err == nil && status.CurrentState == windows.SERVICE_STOPPED:
		return true
	}
	return !startedAsService()
}

// queryService needs no administrator, unlike winservice's functions. A user who
// signed in over the network may not ask and gets ERROR_ACCESS_DENIED, but only
// for a service that exists.
func queryService(name string) (windows.SERVICE_STATUS_PROCESS, error) {
	var status windows.SERVICE_STATUS_PROCESS
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return status, err
	}
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return status, err
	}
	defer func() { _ = windows.CloseServiceHandle(manager) }()
	service, err := windows.OpenService(manager, wide, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return status, err
	}
	defer func() { _ = windows.CloseServiceHandle(service) }()
	size := uint32(unsafe.Sizeof(status))
	err = windows.QueryServiceStatusEx(service, windows.SC_STATUS_PROCESS_INFO, (*byte)(unsafe.Pointer(&status)), size, &size)
	return status, err
}

// inFolder reports whether path is folder or below it, by whatever names. An
// error means that it could not tell.
func inFolder(path, folder string) (bool, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	if below(winpath.Plain(path), folder) {
		return true, nil
	}
	// A service's folder that this user may not open goes by the real path of the
	// folder above it.
	realFolder, _ := realPath(folder)
	realUsed, err := realPath(path)
	if below(realUsed, realFolder) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	// The same folder can have two real paths, as over a share of this computer.
	want, wantErr := os.Stat(folder)
	for dir := realUsed; ; dir = filepath.Dir(dir) {
		if got, gotErr := os.Stat(dir); wantErr == nil && gotErr == nil && os.SameFile(got, want) {
			return true, nil
		}
		if dir == filepath.Dir(dir) {
			return false, nil
		}
	}
}

// below reports whether path is folder or in it, by name.
func below(path, folder string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, `..\`)
}

// realPath is path with links and short names resolved. What is not there yet
// keeps its name below the nearest folder that is. The same goes for what cannot
// be opened, and that is the error: it may be a link to anywhere.
func realPath(path string) (string, error) {
	var refused error
	for dir := filepath.Clean(path); ; dir = filepath.Dir(dir) {
		found, err := openedPath(dir)
		if err == nil {
			rest, relErr := filepath.Rel(dir, path)
			return filepath.Join(found, rest), errors.Join(refused, relErr)
		}
		if _, statErr := os.Lstat(dir); refused == nil && (statErr == nil || !errors.Is(err, fs.ErrNotExist)) {
			refused = &os.PathError{Op: "open", Path: dir, Err: err}
		}
		if dir == filepath.Dir(dir) {
			return path, errors.Join(refused, err)
		}
	}
}

// openedPath is the real path of what is at path, which has to be there.
func openedPath(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	handle, err := windows.CreateFile(name, 0, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	found, err := winpath.Name(func(buf *uint16, size uint32) (uint32, error) {
		return windows.GetFinalPathNameByHandle(handle, buf, size, 0)
	})
	return winpath.Plain(found), err
}
