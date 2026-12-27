// SPDX-License-Identifier: BUSL-1.1

package iperf3

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi32                  = windows.NewLazySystemDLL("advapi32.dll")
	procLogonUser             = advapi32.NewProc("LogonUserW")
	procCreateRestrictedToken = advapi32.NewProc("CreateRestrictedToken")
)

// account is the SID of LocalService if this process runs as LocalSystem, and empty
// otherwise: then the program runs as whoever starts it. If Windows does not say who this
// is, it counts as LocalSystem.
func account() string {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err == nil && !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		return ""
	}
	return "S-1-5-19"
}

// confine lets cmd run as [account] says.
func confine(cmd *exec.Cmd) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	env := os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if account() != "" {
		token, tokenErr := localService()
		if tokenErr != nil {
			return tokenErr
		}
		// What Windows gives LocalService, and none of the service's own settings.
		if env, err = token.Environ(false); err != nil {
			return err
		}
		cmd.SysProcAttr.Token = syscall.Token(token)
	}
	cmd.Env = withPath(env, cmd.Dir, system, filepath.Dir(system))
	return nil
}

func withPath(env []string, dirs ...string) []string {
	kept := []string{"PATH=" + strings.Join(dirs, ";")}
	for _, entry := range env {
		if name, _, _ := strings.Cut(entry, "="); !strings.EqualFold(name, "PATH") {
			kept = append(kept, entry)
		}
	}
	return kept
}

var (
	localServiceMu    sync.Mutex
	localServiceToken windows.Token
)

// localService returns a token for NT AUTHORITY\LocalService without its privileges, one
// of which is to act as whoever connects to it. The token is kept for as long as the
// process runs.
func localService() (windows.Token, error) {
	localServiceMu.Lock()
	defer localServiceMu.Unlock()
	if localServiceToken != 0 {
		return localServiceToken, nil
	}
	const (
		logonService        = 5 // LOGON32_LOGON_SERVICE
		defaultProvider     = 0 // LOGON32_PROVIDER_DEFAULT
		disableMaxPrivilege = 1 // DISABLE_MAX_PRIVILEGE
	)
	name, err := windows.UTF16PtrFromString("LocalService")
	if err != nil {
		return 0, err
	}
	authority, err := windows.UTF16PtrFromString("NT AUTHORITY")
	if err != nil {
		return 0, err
	}
	var full, limited windows.Token
	ok, _, err := procLogonUser.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(authority)), 0,
		logonService, defaultProvider, uintptr(unsafe.Pointer(&full)))
	if ok == 0 {
		return 0, fmt.Errorf("log on as LocalService: %w", err)
	}
	defer func() { _ = full.Close() }()
	ok, _, err = procCreateRestrictedToken.Call(uintptr(full), disableMaxPrivilege, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&limited)))
	if ok == 0 {
		return 0, fmt.Errorf("take the privileges away: %w", err)
	}
	localServiceToken = limited
	return limited, nil
}
