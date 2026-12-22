// SPDX-License-Identifier: BUSL-1.1

// Package windowstest helps tests act as the other accounts of a Windows
// machine.
package windowstest

import (
	"crypto/rand"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// AsAnotherUser runs f as a new, unprivileged local user, to prove what other
// people on the machine can and cannot open. It adds a local account, so it
// skips the test outside CI.
func AsAnotherUser(t *testing.T, f func()) {
	t.Helper()
	if os.Getenv("CI") == "" {
		t.Skip("adds a local user account; runs on CI only")
	}
	const name = "roots-test"
	// net.exe asks a question about a password over 14 characters.
	password := rand.Text()[:10] + "-aA1"
	net := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), "net.exe")
		cmd.Args = append(append(cmd.Args, "user", name), args...)
		return cmd.CombinedOutput()
	}
	if out, err := net(password, "/add"); err != nil {
		t.Fatalf("add a local user: %v: %s", err, out)
	}
	defer func() {
		if out, err := net("/delete"); err != nil {
			t.Errorf("remove the local user: %v: %s", err, out)
		}
	}()

	token := logOn(t, name, password)
	defer token.Close()
	var impersonation windows.Token
	err := windows.DuplicateTokenEx(token, windows.TOKEN_QUERY|windows.TOKEN_IMPERSONATE, nil,
		windows.SecurityImpersonation, windows.TokenImpersonation, &impersonation)
	if err != nil {
		t.Fatalf("duplicate the token: %v", err)
	}
	defer impersonation.Close()

	// Impersonation belongs to the thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err = windows.SetThreadToken(nil, impersonation); err != nil {
		t.Fatalf("impersonate: %v", err)
	}
	defer func() {
		if revertErr := windows.RevertToSelf(); revertErr != nil {
			t.Errorf("revert: %v", revertErr)
		}
	}()
	f()
}

func logOn(t *testing.T, name, password string) windows.Token {
	t.Helper()
	const (
		logonNetwork    = 3
		providerDefault = 0
	)
	var token windows.Token
	ok, _, err := windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW").Call(
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(name))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("."))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(password))),
		logonNetwork, providerDefault, uintptr(unsafe.Pointer(&token)))
	if ok == 0 {
		t.Fatalf("log on: %v", err)
	}
	return token
}

// DropBackupPrivileges turns off the backup and restore privileges, which an
// elevated shell holds switched off, so a test sees what a command meets when
// it starts.
func DropBackupPrivileges(t *testing.T) {
	t.Helper()
	var token windows.Token
	err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token)
	if err != nil {
		t.Fatalf("open the process token: %v", err)
	}
	defer token.Close()
	for _, name := range []string{"SeBackupPrivilege", "SeRestorePrivilege"} {
		privileges := windows.Tokenprivileges{PrivilegeCount: 1}
		if err = windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &privileges.Privileges[0].Luid); err != nil {
			t.Fatalf("look up %s: %v", name, err)
		}
		if err = windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil); err != nil {
			t.Fatalf("turn off %s: %v", name, err)
		}
	}
}
