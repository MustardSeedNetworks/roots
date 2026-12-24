// SPDX-License-Identifier: BUSL-1.1

package keptsettings_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/winservice"
)

var want = []string{`WIDGET_DATA_DIR=D:\Widget\data`, "WIDGET_PORT=1"}

// kept is an update's folder with the settings of a service, and its record. The
// service itself is not registered.
func kept(t *testing.T) (service, folder string) {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an elevated token")
	}
	service = fmt.Sprintf("RootsKeptSettings%d-%s", os.Getpid(), filepath.Base(t.Name()))
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(programData, service)
	folder = filepath.Join(parent, ".widget-update-1")
	for _, dir := range []string{parent, folder} {
		if err := securedir.Ensure(dir, securedir.Options{}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(parent)
		_ = registry.DeleteKey(registry.LOCAL_MACHINE, keyOf(service))
	})
	err = securedir.WriteFile(filepath.Join(folder, keptsettings.FileName),
		[]byte(`{"environment":["WIDGET_DATA_DIR=D:\\Widget\\data","WIDGET_PORT=1"]}`), securedir.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = keptsettings.Point(service, folder); err != nil {
		t.Fatal(err)
	}
	return service, folder
}

func keyOf(service string) string { return `SOFTWARE\MustardSeedNetworks\` + service }

func recorded(service string) bool {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, keyOf(service), registry.QUERY_VALUE)
	if err == nil {
		_ = key.Close()
	}
	return err == nil
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %q: %v: %s", name, args, err, out)
	}
}

func TestSettingsAreFoundWithoutTheServicesOwn(t *testing.T) {
	service, folder := kept(t)
	if env, err := winservice.InstalledEnvironment(service); err != nil || !slices.Equal(env, want) {
		t.Errorf("a service that is not registered has %q, %v; want %q", env, err, want)
	}

	path := `SYSTEM\CurrentControlSet\Services\` + service
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = key.Close(); _ = registry.DeleteKey(registry.LOCAL_MACHINE, path) }()
	if env, err := winservice.InstalledEnvironment(service); err != nil || !slices.Equal(env, want) {
		t.Errorf("one registered without settings has %q, %v; want %q", env, err, want)
	}
	own := []string{"WIDGET_PORT=2"}
	if err = key.SetStringsValue("Environment", own); err != nil {
		t.Fatal(err)
	}
	if env, err := winservice.InstalledEnvironment(service); err != nil || !slices.Equal(env, own) {
		t.Errorf("one with its own has %q, %v; want %q", env, err, own)
	}

	if err = keptsettings.Forget(service, folder+"0"); err != nil || !recorded(service) {
		t.Errorf("another update's end removed the record (%v)", err)
	}
	if err = keptsettings.Forget(service, folder); err != nil || recorded(service) {
		t.Errorf("the update's end left the record (%v)", err)
	}
}

func TestARecordThatOthersCanWriteIsIgnored(t *testing.T) {
	for name, access := range map[string]string{
		"rights": "O:BAD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KRKW;;;BU)",
		"owner":  "O:BUD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KR;;;BU)",
	} {
		t.Run(name, func(t *testing.T) {
			service, _ := kept(t)
			// Handing a key to somebody else takes the right to restore.
			if err := securedir.EnableBackupPrivileges(); err != nil {
				t.Fatal(err)
			}
			sd, err := windows.SecurityDescriptorFromString(access)
			if err != nil {
				t.Fatal(err)
			}
			owner, _, ownerErr := sd.Owner()
			dacl, _, daclErr := sd.DACL()
			err = errors.Join(ownerErr, daclErr, windows.SetNamedSecurityInfo(`MACHINE\`+keyOf(service), windows.SE_REGISTRY_KEY,
				windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
				owner, nil, dacl, nil))
			if err != nil {
				t.Fatal(err)
			}
			if env, err := keptsettings.Environment(service); err != nil || env != nil {
				t.Errorf("Environment = %q, %v; want none", env, err)
			}
		})
	}
}

func TestAFolderThatOthersCanWriteStops(t *testing.T) {
	service, folder := kept(t)
	run(t, "icacls.exe", folder, "/grant", "*S-1-5-32-545:(OI)(CI)M")
	if env, err := keptsettings.Environment(service); err == nil || env != nil {
		t.Errorf("Environment = %q, %v; want an error", env, err)
	}
}

func TestARecordWithoutItsFolder(t *testing.T) {
	service, folder := kept(t)
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if env, err := keptsettings.Environment(service); err != nil || env != nil || recorded(service) {
		t.Errorf("Environment = %q, %v, record left %v; want none of them", env, err, recorded(service))
	}

	// Its disk may only be missing.
	if err := keptsettings.Point(service, filepath.Join(folder, "gone", ".widget-update-1")); err != nil {
		t.Fatal(err)
	}
	_, err := keptsettings.Environment(service)
	if err == nil || !strings.Contains(err.Error(), keyOf(service)) || !recorded(service) {
		t.Errorf("Environment = %v, record left %v; want an error that names the key", err, recorded(service))
	}
}
