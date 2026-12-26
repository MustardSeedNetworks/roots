// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package truststore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// useMachineStore lets a test change this computer's LocalMachine\Root, which it
// does only where CI asks for it, and only with certificates it made. When the
// test ends, this computer's own part must hold exactly what it held before. The
// merged view is not compared: Windows adds public roots to it by itself.
func useMachineStore(t *testing.T) {
	t.Helper()
	if os.Getenv("ROOTS_TEST_TRUST_STORE") == "" {
		t.Skip("ROOTS_TEST_TRUST_STORE is not set, so this computer's trust store is left alone")
	}
	before := certsIn(t, ownRoot)
	t.Cleanup(func() {
		if after := certsIn(t, ownRoot); !sameCerts(before, after) {
			t.Errorf("LocalMachine\\Root held %d certificates and now holds %d, or others", len(before), len(after))
		}
	})
}

func certsIn(t *testing.T, view uintptr) (all [][]byte) {
	t.Helper()
	store, err := openRoot(view, windows.CERT_STORE_READONLY_FLAG)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CertCloseStore(store, 0) }()
	if err := eachCert(store, func(_ *windows.CertContext, der []byte) error {
		all = append(all, bytes.Clone(der))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return all
}

func sameCerts(a, b [][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	count := map[string]int{}
	for i := range a {
		count[string(a[i])]++
		count[string(b[i])]--
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

// copies is how many times the merged view holds cd.
func copies(t *testing.T, cd certData) (n int) {
	t.Helper()
	for _, der := range certsIn(t, mergedRoot) {
		if bytes.Equal(der, cd.cert.Raw) {
			n++
		}
	}
	return n
}

// removeAtEnd takes cd out at the end of the test, whatever happened, and checks
// that no part of the store still holds it.
func removeAtEnd(t *testing.T, cd certData) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := uninstallPlatform(context.WithoutCancel(t.Context()), "", cd); err != nil {
			t.Error(err)
		}
		if n := copies(t, cd); n != 0 {
			t.Errorf("the test leaves its certificate in the store %d times", n)
		}
	})
}

// throwaway is a certificate no store holds.
func throwaway(t *testing.T, commonName string) certData {
	t.Helper()
	cd := unconstrainedCert(t, commonName, true)
	removeAtEnd(t, cd)
	return cd
}

func TestWindowsStore(t *testing.T) {
	useMachineStore(t)
	cd, sibling := throwaway(t, "roots truststore test"), throwaway(t, "roots truststore test")
	if _, err := installPlatform(t.Context(), "", sibling); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time it is there already
		res, err := installPlatform(t.Context(), "", cd)
		if err != nil || len(res.Stores) != 1 || copies(t, cd) != 1 {
			t.Fatalf("install = %+v, %v; the store holds it %d times, want once", res, err, copies(t, cd))
		}
	}
	found, skipped, err := trustedPlatform(t.Context(), "", "roots truststore test")
	if err != nil || len(skipped) != 0 || len(found) != 2 || !holds(found, cd) || !holds(found, sibling) {
		t.Fatalf("trusted = %d certificates, skipped %v, %v; want both", len(found), skipped, err)
	}
	res, err := uninstallPlatform(t.Context(), "", cd)
	if err != nil || len(res.Stores) != 1 || copies(t, cd) != 0 {
		t.Fatalf("uninstall = %+v, %v; the store holds it %d times, want none", res, err, copies(t, cd))
	}
	res, err = uninstallPlatform(t.Context(), "", cd)
	if err != nil || len(res.Stores) != 0 || len(res.Skipped) != 1 {
		t.Fatalf("uninstall of a missing certificate = %+v, %v; want one skip", res, err)
	}
	// It has the same name and the same serial number.
	if copies(t, sibling) != 1 {
		t.Error("removing one certificate removed another of the same name")
	}
}

// inEnterprise puts cd in the enterprise's root store, as an administrator of the
// domain would, until the end of the test.
func inEnterprise(t *testing.T, cd certData) {
	t.Helper()
	name, err := windows.UTF16PtrFromString("Root")
	if err != nil {
		t.Fatal(err)
	}
	store, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM_REGISTRY, 0, 0,
		windows.CERT_SYSTEM_STORE_LOCAL_MACHINE_ENTERPRISE, uintptr(unsafe.Pointer(name)))
	runtime.KeepAlive(name)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := certContext(cd.cert)
	if err != nil {
		t.Fatal(err)
	}
	var added *windows.CertContext
	if err := windows.CertAddCertificateContextToStore(store, cert, windows.CERT_STORE_ADD_NEW, &added); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := windows.CertDeleteCertificateFromStore(added); err != nil {
			t.Errorf("take the certificate out of the enterprise's store: %v", err)
		}
		_ = windows.CertFreeCertificateContext(cert)
		_ = windows.CertCloseStore(store, 0)
	})
}

// Windows shows the enterprise's root store as part of the machine's, so one
// certificate can be in it twice. install-ca adds and removes only this
// computer's own copy, and says that the other is still trusted.
func TestInstallCAWindowsBesideTheEnterprise(t *testing.T) {
	useMachineStore(t)
	o, renew := windowsProduct(t, "one")
	cd := renew()
	inEnterprise(t, cd)

	var out bytes.Buffer
	if err := InstallCA(t.Context(), &out, o); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if n := copies(t, cd); n != 2 {
		t.Fatalf("the store holds it %d times, want the enterprise's copy and this computer's", n)
	}
	if found, _, err := trustedPlatform(t.Context(), "", o.Cert.CommonName); err != nil || len(found) != 1 {
		t.Errorf("trusted = %d certificates, %v; want it listed once", len(found), err)
	}
	const removed = "Removed the previously trusted certificate"
	for i, want := range []bool{true, false} { // the second time only the enterprise's is there
		out.Reset()
		if err := UninstallCA(t.Context(), &out, o); err != nil {
			t.Fatalf("uninstall %d: %v\n%s", i+1, err, out.String())
		}
		if n := copies(t, cd); n != 1 {
			t.Errorf("uninstall %d: the store holds it %d times, want the enterprise's copy", i+1, n)
		}
		if strings.Contains(out.String(), removed) != want {
			t.Errorf("uninstall %d: says it removed one, want %v:\n%s", i+1, want, out.String())
		}
		if said := Fingerprint(cd.cert) + ": it comes from group policy or the enterprise's root store"; strings.Count(out.String(), said) != 1 {
			t.Errorf("uninstall %d does not say once that the enterprise's is still trusted:\n%s", i+1, out.String())
		}
	}
}

// Two products on one computer: each install and uninstall leaves the other's
// certificate alone, and so does a renewal.
func TestInstallCAWindowsSideBySide(t *testing.T) {
	useMachineStore(t)
	installAndUninstall(t)
}

const childEnv = "ROOTS_TEST_NO_PROGRAMS"

// install-ca works where no program can be started, PowerShell and certutil
// included: the test runs again in a process that may have no other beside it.
func TestInstallCAWindowsStartsNoProgram(t *testing.T) {
	useMachineStore(t)
	if os.Getenv(childEnv) == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		child := exec.CommandContext(t.Context(), exe, "-test.run=^"+t.Name()+"$", "-test.v")
		child.Env = append(os.Environ(), childEnv+"=1")
		out, err := child.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()) {
			t.Fatalf("without other programs: %v\n%s", err, out)
		}
		return
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	limit := windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS, ActiveProcessLimit: 1}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectBasicLimitInformation,
		uintptr(unsafe.Pointer(&limit)), uint32(unsafe.Sizeof(limit))); err != nil {
		t.Fatal(err)
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		t.Fatal(err)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for _, program := range []string{`WindowsPowerShell\v1.0\powershell.exe`, "certutil.exe"} {
		if err := exec.CommandContext(t.Context(), filepath.Join(system, program), "-?").Run(); err == nil {
			t.Fatalf("%s could be started, so this shows nothing", program)
		}
	}
	installAndUninstall(t)
}

// windowsProduct is a product with its own certificate directory and record, and
// what makes its service generate a new certificate.
func windowsProduct(t *testing.T, name string) (CAOptions, func() certData) {
	t.Helper()
	programData, err := os.OpenRoot(os.Getenv("ProgramData"))
	if err != nil {
		t.Fatal(err)
	}
	record := fmt.Sprintf("roots-truststore-test-%d-%s", os.Getpid(), name)
	t.Cleanup(func() {
		_ = programData.RemoveAll(record)
		_ = programData.Close()
	})
	dir := t.TempDir()
	o := CAOptions{
		Product: name, Locator: httpserver.Locator{Dir: dir}, StartHint: name, Port: 8443,
		Cert:   httpserver.CertOptions{CommonName: "roots truststore test " + name, DNSNames: []string{"localhost"}},
		Record: Record{Dir: filepath.Join(programData.Name(), record)},
	}
	return o, func() certData {
		cd := parsed(t, writeCertWith(t, dir, o.Cert))[0]
		removeAtEnd(t, cd)
		return cd
	}
}

// installAndUninstall runs InstallCA and UninstallCA for two products as their
// installers do.
func installAndUninstall(t *testing.T) {
	t.Helper()
	var out bytes.Buffer
	run := func(op func() error) {
		t.Helper()
		if err := op(); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
	}
	one, newOne := windowsProduct(t, "one")
	two, newTwo := windowsProduct(t, "two")
	first, other := newOne(), newTwo()
	run(func() error { return InstallCA(t.Context(), &out, one) })
	run(func() error { return InstallCA(t.Context(), &out, two) })
	renewed := newOne()
	run(func() error { return InstallCA(t.Context(), &out, one) })
	if copies(t, first) != 0 || copies(t, renewed) != 1 || copies(t, other) != 1 {
		t.Fatalf("after the renewal the store holds the old one %d times, the new one %d and the other product's %d; want 0, 1, 1\n%s",
			copies(t, first), copies(t, renewed), copies(t, other), out.String())
	}
	run(func() error { return UninstallCA(t.Context(), &out, one) })
	if copies(t, renewed) != 0 || copies(t, other) != 1 {
		t.Fatalf("after the uninstall the store holds it %d times and the other product's %d; want 0, 1\n%s",
			copies(t, renewed), copies(t, other), out.String())
	}
	run(func() error { return UninstallCA(t.Context(), &out, two) })
	if copies(t, other) != 0 {
		t.Fatalf("the other product's certificate is left\n%s", out.String())
	}
}

// Without an administrator's rights the store can be listed and not changed, and
// the error says what to do about it.
func TestWindowsStoreNeedsAnAdministrator(t *testing.T) {
	useMachineStore(t)
	added, held := throwaway(t, "roots truststore test"), throwaway(t, "roots truststore test")
	if _, err := installPlatform(t.Context(), "", held); err != nil {
		t.Fatal(err)
	}
	asOrdinaryUser(t, func() {
		if _, _, err := trustedPlatform(t.Context(), "", "roots truststore test"); err != nil {
			t.Errorf("list: %v", err)
		}
		_, installErr := installPlatform(t.Context(), "", added)
		_, uninstallErr := uninstallPlatform(t.Context(), "", held)
		for name, err := range map[string]error{"install": installErr, "uninstall": uninstallErr} {
			if !errors.Is(err, fs.ErrPermission) {
				t.Errorf("%s = %v, want a permission error", name, err)
			}
			if err != nil && !strings.Contains(failure(CAOptions{Product: "one"}, name+" failed", err).Error(), "PowerShell as administrator") {
				t.Errorf("%s: the error does not say to run as administrator: %v", name, err)
			}
		}
	})
	if copies(t, added) != 0 || copies(t, held) != 1 {
		t.Errorf("the store holds the added one %d times and the removed one %d; want 0, 1", copies(t, added), copies(t, held))
	}
}

// asOrdinaryUser runs fn on a thread whose token has given up the administrator's
// rights, as a program started without elevation has.
func asOrdinaryUser(t *testing.T, fn func()) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var own windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ALL_ACCESS, &own); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = own.Close() }()
	const luaToken = 4
	var limited, impersonation windows.Token
	restrict := windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")
	if ok, _, err := restrict.Call(uintptr(own), luaToken, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&limited))); ok == 0 {
		t.Fatal(err)
	}
	defer func() { _ = limited.Close() }()
	if err := windows.DuplicateTokenEx(limited, windows.TOKEN_ALL_ACCESS, nil, windows.SecurityImpersonation,
		windows.TokenImpersonation, &impersonation); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = impersonation.Close() }()
	if err := windows.SetThreadToken(nil, impersonation); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := windows.RevertToSelf(); err != nil {
			t.Error(err)
		}
	}()
	fn()
}
