// SPDX-License-Identifier: BUSL-1.1

package updatetest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

const (
	taskStart = 30 * time.Second
	// standIn is what the update task runs in place of the update verb. It
	// outlives the test, which ends it.
	standIn        = "ping.exe -n 600 127.0.0.1"
	standInProcess = "PING.EXE"
)

// MSI is one product's installer at two versions, built by the fleet
// windows-msi action.
type MSI struct {
	Product update.Product
	// ProductName is the action's product-name.
	ProductName string
	// Task is the action's update-task-name.
	Task string
	// Older and Newer are the paths of the two packages, and OlderVersion and
	// NewerVersion what `<binary> version` prints for each.
	Older, OlderVersion string
	Newer, NewerVersion string
}

// Run installs the older package, updates it to the newer one and rolls it
// back, as the update verb does: with the installed executable in use, and
// from the scheduled task that the package registers again. After each step
// the executable, the service and the task are the package's, the task that
// was running still runs, a firewall rule the operator declined is still
// absent, and the service keeps the environment the operator gave it. It uninstalls the product when the test ends.
func (m MSI) Run(t *testing.T) {
	t.Helper()
	h := host{T: t, msi: m, exe: filepath.Join(
		os.Getenv("ProgramFiles"), m.Product.WindowsPackage.InstallDir, m.Product.Name+".exe")}
	h.run("msiexec.exe", "/i", m.Older, "/qn", "/norestart", "FIREWALL=0", "TRUSTCERT=0")
	t.Cleanup(h.uninstall)
	h.setEnvironment()
	h.assertInstalled(m.OlderVersion)

	h.run("schtasks.exe", "/Create", "/F", "/TN", m.Task, "/SC", "DAILY", "/ST", "03:00", "/RU", "SYSTEM", "/TR", standIn)
	h.run("schtasks.exe", "/Run", "/TN", m.Task)
	h.waitForTask()
	// A mapped executable, like a running one, can be renamed but not replaced.
	mapped, err := windows.LoadLibraryEx(h.exe, 0, windows.DONT_RESOLVE_DLL_REFERENCES)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.FreeLibrary(mapped) })

	method, err := update.Detect(t.Context(), update.ExecRunner, m.Product, "windows", h.exe, m.OlderVersion)
	if err != nil || method.Name() != "msi" {
		t.Fatalf("Detect = %v, %v; want the MSI", method, err)
	}
	h.move(method, method.Apply, m.Newer, m.NewerVersion)
	h.move(method, method.Reapply, m.Older, m.OlderVersion)
	h.move(method, method.Apply, m.Newer, m.NewerVersion)
	h.recoverByHand()
}

// recoverByHand puts the older package back with the commands an operator is
// given in docs/update-recovery.md, for a newer release whose program cannot
// run, and checks that they leave the data alone.
func (h host) recoverByHand() {
	h.Helper()
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		h.Fatal(err)
	}
	kept := filepath.Join(programData, h.msi.Product.WindowsPackage.InstallDir, "updatetest-kept.txt")
	if err = os.WriteFile(kept, []byte("kept"), 0o600); err != nil {
		h.Fatal(err)
	}
	h.Cleanup(func() { _ = os.Remove(kept) })
	// Windows can give the file to the account the test runs as, and a service
	// refuses to start on a data directory that holds another account's files.
	h.run("icacls.exe", kept, "/setowner", "*S-1-5-32-544")
	h.run("powershell.exe", "-NoProfile", "-Command", `$ErrorActionPreference = 'Stop'
$code = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*' |
  Where-Object DisplayName -eq '`+h.msi.ProductName+`').PSChildName
if (-not $code) { throw 'the product is not in the list of installed apps' }
Start-Process -Wait msiexec "/x $code /qn /norestart UPGRADINGPRODUCTCODE=$code"
Start-Process -Wait msiexec "/i `+"`\"`"+h.msi.Older+"`\"`"+` /qn /norestart FIREWALL=0 TRUSTCERT=0 OPENSETUP=0"`)
	if out := h.run(h.exe, "version"); !strings.Contains(out, h.msi.OlderVersion) {
		h.Fatalf("after the recovery by hand %q is installed, want %s", out, h.msi.OlderVersion)
	}
	if _, err = os.Stat(kept); err != nil {
		h.Fatalf("the recovery by hand removed the product's data: %v", err)
	}
}

// host is the machine the package is installed on.
type host struct {
	*testing.T

	msi MSI
	exe string
}

func (h host) run(name string, args ...string) string {
	h.Helper()
	out, err := update.ExecRunner(h.Context(), name, args...)
	if err != nil {
		h.Fatal(err)
	}
	return string(out)
}

// move takes the install to version with apply, between a stop and a start.
func (h host) move(method update.Method, apply func(context.Context, string) error, path, version string) {
	h.Helper()
	if err := method.Stop(h.Context()); err != nil {
		h.Fatal(err)
	}
	if err := apply(h.Context(), path); err != nil {
		h.Fatalf("to %s: %v", version, err)
	}
	if err := method.Start(h.Context()); err != nil {
		h.Fatal(err)
	}
	h.assertInstalled(version)
	if !h.taskRunning() {
		h.Fatalf("the move to %s ended the task it would run as", version)
	}
	if _, err := update.ExecRunner(h.Context(), "netsh.exe", "advfirewall", "firewall", "show", "rule",
		"name="+h.msi.ProductName+" web interface"); err == nil {
		h.Fatalf("the move to %s opened the firewall the operator left closed", version)
	}
}

func (h host) assertInstalled(version string) {
	h.Helper()
	if out := h.run(h.exe, "version"); !strings.Contains(out, version) {
		h.Fatalf("installed %q, want %s", out, version)
	}
	if out := h.run("sc.exe", "query", h.msi.Product.WindowsService); !strings.Contains(out, "RUNNING") {
		h.Fatalf("the service is not running:\n%s", out)
	}
	if env := h.environment(); !slices.Equal(env, operatorEnvironment()) {
		h.Fatalf("the service's environment is %q, want the operator's %q", env, operatorEnvironment())
	}
	if out := h.run("schtasks.exe", "/Query", "/TN", h.msi.Task, "/XML"); !strings.Contains(out, "update --scheduled") {
		h.Fatalf("the update task is not the package's:\n%s", out)
	}
}

// operatorEnvironment is what an operator sets on the service. No product reads
// these names.
func operatorEnvironment() []string {
	return []string{"UPDATETEST_ADDR=127.0.0.1:1", `UPDATETEST_DIR=D:\a [b] {c}`}
}

func (h host) setEnvironment() {
	h.Helper()
	key := h.serviceKey(registry.SET_VALUE)
	defer key.Close()
	if err := key.SetStringsValue("Environment", operatorEnvironment()); err != nil {
		h.Fatal(err)
	}
}

func (h host) environment() []string {
	h.Helper()
	key := h.serviceKey(registry.QUERY_VALUE)
	defer key.Close()
	env, _, err := key.GetStringsValue("Environment")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		h.Fatal(err)
	}
	return env
}

func (h host) serviceKey(access uint32) registry.Key {
	h.Helper()
	key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SYSTEM\CurrentControlSet\Services\`+h.msi.Product.WindowsService, access)
	if err != nil {
		h.Fatal(err)
	}
	return key
}

func (h host) taskRunning() bool {
	h.Helper()
	return strings.Contains(strings.ToUpper(h.run("tasklist.exe", "/FI", "IMAGENAME eq "+standInProcess)), standInProcess)
}

func (h host) waitForTask() {
	h.Helper()
	for deadline := time.Now().Add(taskStart); !h.taskRunning(); time.Sleep(time.Second) {
		if time.Now().After(deadline) {
			h.Fatal("the update task did not start")
		}
	}
}

// uninstall leaves the machine without the product. The test's context has
// ended by then.
func (h host) uninstall() {
	ctx := context.WithoutCancel(h.Context())
	_, _ = update.ExecRunner(ctx, "taskkill.exe", "/F", "/IM", standInProcess)
	if _, err := update.ExecRunner(ctx, "powershell.exe", "-NoProfile", "-Command",
		"Get-Package -Name '"+h.msi.ProductName+"' -ProviderName msi | Uninstall-Package -Force | Out-Null"); err != nil {
		h.Errorf("uninstall %s: %v", h.msi.ProductName, err)
	}
}
