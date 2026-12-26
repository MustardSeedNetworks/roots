// SPDX-License-Identifier: BUSL-1.1

package securedirtest

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

const childEnv = "SECUREDIRTEST_WITHOUT_RIGHTS"

// WithoutAdministratorsRights runs the test t once more, in a process of the same
// user that has no administrator's rights, and fails with it. There it calls run with
// what prepare returned here, where the rights still are. It is for a test at the top
// level that has nothing else in it.
func WithoutAdministratorsRights(t *testing.T, prepare func() string, run func(prepared string)) {
	t.Helper()
	if prepared, child := os.LookupEnv(childEnv); child {
		if windows.GetCurrentProcessToken().IsElevated() {
			t.Fatal("this process still has an administrator's rights, so it proves nothing")
		}
		run(prepared)
		return
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an administrator, to have rights that it can take away")
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	token := standardToken(t)
	defer token.Close()
	cmd := exec.CommandContext(t.Context(), program, "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.v", "-test.count=1")
	temp := usersDir(t)
	cmd.Env = append(os.Environ(), childEnv+"="+prepare(), "TEMP="+temp, "TMP="+temp)
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(token)}
	out, err := cmd.CombinedOutput()
	t.Logf("without an administrator's rights:\n%s", out)
	if err != nil {
		t.Errorf("it failed there: %v", err)
	} else if !strings.Contains(string(out), "--- PASS: "+t.Name()) {
		t.Error("it did not run there")
	}
}

// usersDir is a temporary directory that this process's user may use without an
// administrator's rights. The one that the tests run in can be for administrators only.
func usersDir(t *testing.T) string {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatalf("let %s use %s: %v", user.User.Sid, dir, err)
	}
	return dir
}

// standardToken is this process's token as Windows makes it for a program that an
// administrator starts without elevation.
func standardToken(t *testing.T) windows.Token {
	t.Helper()
	const luaToken = 0x4
	var own, standard windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ALL_ACCESS, &own); err != nil {
		t.Fatalf("open the process token: %v", err)
	}
	defer own.Close()
	ok, _, err := windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken").Call(
		uintptr(own), luaToken, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&standard)))
	if ok == 0 {
		t.Fatalf("take the administrator's rights away: %v", err)
	}
	return standard
}
