// SPDX-License-Identifier: BUSL-1.1

package openurl

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// noSession is what WTSGetActiveConsoleSessionId returns while no session is
// attached to the console.
const noSession = 0xFFFFFFFF

// swShowNormal is SW_SHOWNORMAL.
const swShowNormal = 1

func open(_ context.Context, rawURL string) error {
	system, err := isLocalSystem()
	if err != nil {
		return err
	}
	if system {
		return openAsConsoleUser(rawURL)
	}
	// An operator's own process: the shell opens the link in their browser.
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return fmt.Errorf("openurl: %w", err)
	}
	target, err := windows.UTF16PtrFromString(rawURL)
	if err != nil {
		return fmt.Errorf("openurl: %w", err)
	}
	if err = windows.ShellExecute(0, verb, target, nil, nil, swShowNormal); err != nil {
		return fmt.Errorf("openurl: start the browser: %w", err)
	}
	return nil
}

func isLocalSystem() (bool, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, fmt.Errorf("openurl: read the process identity: %w", err)
	}
	return u.User.Sid.IsWellKnown(windows.WinLocalSystemSid), nil
}

// openAsConsoleUser starts the URL handler in the active console session under
// that session's user token. Only LocalSystem may ask for another session's
// token, which is why a service or an MSI's deferred custom action can and an
// administrator's process cannot.
func openAsConsoleUser(rawURL string) error {
	session := windows.WTSGetActiveConsoleSessionId()
	if session == noSession {
		return ErrNoConsoleUser
	}
	var token windows.Token
	if err := windows.WTSQueryUserToken(session, &token); err != nil {
		if errors.Is(err, windows.ERROR_NO_TOKEN) {
			return ErrNoConsoleUser
		}
		return fmt.Errorf("openurl: get the console user's token: %w", err)
	}
	defer func() { _ = token.Close() }()

	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, token, false); err != nil {
		return fmt.Errorf("openurl: build the console user's environment: %w", err)
	}
	defer func() { _ = windows.DestroyEnvironmentBlock(env) }()

	// The shell's URL handler, the one Explorer uses for a link: it starts
	// the user's default browser and exits. A session-0 process cannot call
	// ShellExecute into another session, so it is started directly.
	sysDir, err := windows.GetSystemDirectory()
	if err != nil {
		return fmt.Errorf("openurl: find the system directory: %w", err)
	}
	app := filepath.Join(sysDir, "rundll32.exe")
	appPtr, err := windows.UTF16PtrFromString(app)
	if err != nil {
		return fmt.Errorf("openurl: %w", err)
	}
	cmdLine, err := windows.UTF16PtrFromString(
		syscall.EscapeArg(app) + " url.dll,FileProtocolHandler " + syscall.EscapeArg(rawURL))
	if err != nil {
		return fmt.Errorf("openurl: %w", err)
	}
	desktop, err := windows.UTF16PtrFromString(`winsta0\default`)
	if err != nil {
		return fmt.Errorf("openurl: %w", err)
	}
	si := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{})), Desktop: desktop}
	var pi windows.ProcessInformation
	if err = windows.CreateProcessAsUser(token, appPtr, cmdLine, nil, nil, false,
		windows.CREATE_UNICODE_ENVIRONMENT, env, nil, &si, &pi); err != nil {
		return fmt.Errorf("openurl: start the browser as the console user: %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)
	_ = windows.CloseHandle(pi.Process)
	return nil
}
