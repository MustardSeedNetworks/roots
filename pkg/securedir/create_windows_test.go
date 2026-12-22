// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sharedDir is a directory whose ACL lets every local user read what is
// created in it, as a folder an operator shares does.
func sharedDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	setDACL(t, dir, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;"+currentUserSID(t)+")(A;OICI;0x1200a9;;;WD)")
	return dir
}

func createdIn(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "created")
	file, err := CreateFile(path)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	if _, err = file.WriteString("secret"); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCreateFileTakesNothingFromItsDirectory(t *testing.T) {
	desc, control := readNamed(t, createdIn(t, sharedDir(t)))
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Error("the file inherits its directory's access control")
	}
	want := []string{"0x0:" + sidSystem, "0x0:" + sidAdministrators, "0x0:" + currentUserSID(t)}
	got := grantees(desc)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("access granted to %v, want %v", got, want)
	}
}

// The proof that matters: another user of the machine, who can read an
// ordinary file in the same directory, cannot open this one.
func TestCreateFileIsClosedToAnotherUser(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("adds a local user account; runs on CI only")
	}
	dir := sharedDir(t)
	ordinary := filepath.Join(dir, "ordinary")
	if err := os.WriteFile(ordinary, []byte("shared"), 0o600); err != nil {
		t.Fatal(err)
	}
	private := createdIn(t, dir)

	asAnotherUser(t, func() {
		if _, err := os.ReadFile(ordinary); err != nil {
			t.Errorf("the other user cannot read an ordinary file, so this proves nothing: %v", err)
		}
		if _, err := os.ReadFile(private); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("the other user's read = %v, want permission denied", err)
		}
	})
}

// asAnotherUser runs f as a new, unprivileged local user.
func asAnotherUser(t *testing.T, f func()) {
	t.Helper()
	const name = "securedir-test"
	// net.exe asks a question about a password over 14 characters.
	password := rand.Text()[:10] + "-aA1"
	net := func(args ...string) ([]byte, error) {
		return exec.CommandContext(t.Context(), "net.exe", append([]string{"user", name}, args...)...).CombinedOutput()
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
