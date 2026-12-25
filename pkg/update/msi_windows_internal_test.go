// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package update

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Windows Installer keeps its place in the list per thread, and Go may move a
// goroutine to another one between any two calls.
func TestInstalledPackagesAreListedFromOneThread(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	release := make(chan struct{})
	defer close(release)
	before := windows.GetCurrentThreadId()
	for range 3 {
		takeThread(release)
	}
	if windows.GetCurrentThreadId() == before {
		t.Fatal("the goroutine stayed on its thread, so this test shows nothing")
	}

	upgrade, err := windows.UTF16PtrFromString(anyUpgradeCode(t))
	if err != nil {
		t.Fatal(err)
	}
	related := msiProc("MsiEnumRelatedProductsW")
	codes, err := relatedProducts(func(index uintptr, code *uint16) windows.Errno {
		takeThread(release)
		status, _, _ := related.Call(uintptr(unsafe.Pointer(upgrade)), 0, index, uintptr(unsafe.Pointer(code)))
		return windows.Errno(status)
	})
	if err != nil || len(codes) == 0 {
		t.Errorf("relatedProducts = %v, %v; want the packages", codes, err)
	}
}

// takeThread gives the caller's thread to a goroutine that keeps it until
// release is closed, so with one processor the caller goes on on another one,
// unless it is locked to its own.
func takeThread(release <-chan struct{}) {
	go func() {
		runtime.LockOSThread()
		<-release
	}()
	runtime.Gosched()
}

// anyUpgradeCode is that of a package that is installed here.
func anyUpgradeCode(t *testing.T) string {
	t.Helper()
	key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SOFTWARE\Microsoft\Windows\CurrentVersion\Installer\UpgradeCodes`, registry.READ|registry.WOW64_64KEY)
	if err != nil {
		t.Skipf("no package is installed here: %v", err)
	}
	defer key.Close()
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		t.Fatal(err)
	}
	for _, packed := range names {
		if len(packed) != 32 {
			continue
		}
		code := unpackGUID(packed)
		if codes, listErr := (msiPackage{upgradeCode: code}).Installed(); listErr == nil && len(codes) > 0 {
			return code
		}
	}
	t.Skip("no package is installed here")
	return ""
}

// unpackGUID undoes the order that Windows Installer writes a GUID in: the
// first three groups backwards, and the two digits of every later byte swapped.
func unpackGUID(packed string) string {
	var out []byte
	at := 0
	for _, length := range []int{8, 4, 4, 2, 2, 2, 2, 2, 2, 2, 2} {
		for n := range length {
			out = append(out, packed[at+length-1-n])
		}
		at += length
	}
	return "{" + string(out[:8]) + "-" + string(out[8:12]) + "-" + string(out[12:16]) + "-" + string(out[16:20]) + "-" + string(out[20:]) + "}"
}

func TestCertificateIn(t *testing.T) {
	property := func(id, length byte, content string) string {
		return string([]byte{id, 0, 0, 0, 1, 0, 0, 0, length, 0, 0, 0}) + content
	}
	for name, tt := range map[string]struct{ blob, want string }{
		"after another property": {property(3, 2, "ab") + property(32, 4, "cert") + property(4, 1, "z"), "cert"},
		"none":                   {property(3, 2, "ab"), ""},
		"one that is cut":        {property(32, 9, "cert"), ""},
		"nothing":                {"", ""},
	} {
		if got := string(certificateIn([]byte(tt.blob))); got != tt.want {
			t.Errorf("%s: certificateIn = %q, want %q", name, got, tt.want)
		}
	}
}

func TestIsRuleOf(t *testing.T) {
	const rule = "v2.33|Action=Allow|Active=TRUE|Dir=In|Protocol=6|Profile=Domain|Profile=Private|LPort=8445|Name=NiAC web interface|"
	for _, text := range []string{rule, rule + "Desc=|"} { // the package's, and the same after a repair
		if !isRuleOf(text, "NiAC") || isRuleOf(text, "Seed") || isRuleOf(text, "Ni") {
			t.Errorf("isRuleOf misjudges %s", text)
		}
	}
}
