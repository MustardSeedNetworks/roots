// SPDX-License-Identifier: BUSL-1.1

package keptsettings_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/windowstest"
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

func recorded(service string) bool { return there(keyOf(service)) }

// ownVendorKey is where the test's records are, apart from those of any other test.
func ownVendorKey(t *testing.T) string {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an elevated token")
	}
	path := fmt.Sprintf(`SOFTWARE\RootsKeptSettings%d-%s`, os.Getpid(), t.Name())
	t.Cleanup(keptsettings.SetVendorKey(path))
	t.Cleanup(func() { removeKeys(path) })
	return path
}

// removeKeys removes the key and those right below it.
func removeKeys(path string) {
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.ENUMERATE_SUB_KEYS); err == nil {
		names, _ := key.ReadSubKeyNames(-1)
		_ = key.Close()
		for _, name := range names {
			_ = registry.DeleteKey(registry.LOCAL_MACHINE, path+`\`+name)
		}
	}
	_ = registry.DeleteKey(registry.LOCAL_MACHINE, path)
}

func there(path string) bool {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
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
	if err = keptsettings.Forget(service, folder+"\\"); err != nil || recorded(service) {
		t.Errorf("the update's end left the record (%v)", err)
	}
}

// setAccess gives path, below HKEY_LOCAL_MACHINE, the owner and the entries of sddl.
func setAccess(t *testing.T, path, sddl string) {
	t.Helper()
	// Handing a key to somebody else takes the right to restore.
	if err := securedir.EnableBackupPrivileges(); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, ownerErr := sd.Owner()
	dacl, _, daclErr := sd.DACL()
	err = errors.Join(ownerErr, daclErr, windows.SetNamedSecurityInfo(`MACHINE\`+path, windows.SE_REGISTRY_KEY,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil))
	if err != nil {
		t.Fatal(err)
	}
}

func access(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(`MACHINE\`+path, windows.SE_REGISTRY_KEY,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

// The settings are not passed over in silence: the update would go on with the
// data directory of the package.
func TestARecordThatOthersCanWriteStops(t *testing.T) {
	for name, tc := range map[string]struct {
		sddl  string
		stops bool
	}{
		"others can set values":     {"O:BAD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KRKW;;;BU)", true},
		"others can change rights":  {"O:BAD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KRWD;;;AU)", true},
		"it belongs to somebody":    {"O:BUD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KR;;;BU)", true},
		"the same in other words":   {"O:SYD:(A;CI;KR;;;BU)(A;CI;KA;;;BA)(A;CI;KA;;;SY)", false},
		"others only below it":      {"O:BAD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;CIIO;KA;;;CO)", false},
		"somebody is kept out also": {"O:BAD:P(D;;KA;;;BG)(A;;KA;;;SY)(A;;KA;;;BA)(A;;KR;;;BU)", false},
	} {
		t.Run(name, func(t *testing.T) {
			service, folder := kept(t)
			setAccess(t, keyOf(service), tc.sddl)
			env, err := keptsettings.Environment(service)
			if !tc.stops {
				if err != nil || !slices.Equal(env, want) {
					t.Errorf("Environment = %q, %v; want %q", env, err, want)
				}
				return
			}
			if err == nil || env != nil || !strings.Contains(err.Error(), `reg delete "HKLM\`+keyOf(service)+`" /f`) {
				t.Errorf("Environment = %q, %v; want an error with the command that deletes the key", env, err)
			}
			if err = keptsettings.Forget(service, folder); err == nil || !recorded(service) {
				t.Errorf("Forget = %v, and the record left is %v; want it to stop", err, recorded(service))
			}
			if err = keptsettings.Drop(service); err != nil || recorded(service) {
				t.Errorf("Drop = %v, and the record left is %v", err, recorded(service))
			}
		})
	}
}

// The key all records are below may be there already, with whatever rights.
func TestTheSharedKeyKeepsItsRights(t *testing.T) {
	kept(t) // skips without the rights
	for name, tc := range map[string]struct {
		sddl  string
		stops bool
	}{
		"others can read":      {"O:BAD:(A;CI;KA;;;SY)(A;CI;KA;;;BA)(A;CI;KR;;;BU)(A;CI;KR;;;AC)", false},
		"others can write":     {"O:BAD:P(A;CI;KA;;;SY)(A;CI;KA;;;BA)(A;CI;KRKW;;;BU)", true},
		"it belongs to others": {"O:BUD:P(A;CI;KA;;;SY)(A;CI;KA;;;BA)(A;CI;KR;;;BU)", true},
	} {
		t.Run(name, func(t *testing.T) {
			vendor := fmt.Sprintf(`SOFTWARE\RootsKeptSettings%d`, os.Getpid())
			t.Cleanup(keptsettings.SetVendorKey(vendor))
			key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, vendor, registry.ALL_ACCESS)
			if err != nil {
				t.Fatal(err)
			}
			_ = key.Close()
			t.Cleanup(func() {
				_ = keptsettings.Drop("Widget")
				_ = registry.DeleteKey(registry.LOCAL_MACHINE, vendor)
			})
			setAccess(t, vendor, tc.sddl)
			before := access(t, vendor)
			if err = keptsettings.Point("Widget", `C:\ProgramData\.widget-update-1`); (err != nil) != tc.stops {
				t.Errorf("Point = %v; want an error %v", err, tc.stops)
			}
			if tc.stops && !strings.Contains(err.Error(), "only SYSTEM and Administrators can change it") {
				t.Errorf("Point = %v; want what to do about it", err)
			}
			if after := access(t, vendor); after != before {
				t.Errorf("the shared key had the rights %s and has %s", before, after)
			}
		})
	}
}

// Which account runs the update must not show in the keys it makes: the runner's
// own may own what it creates, and could then change it without elevation.
func TestTheKeysBelongToTheAdministrators(t *testing.T) {
	kept(t) // skips without the rights
	vendor := fmt.Sprintf(`SOFTWARE\RootsKeptSettings%d`, os.Getpid())
	t.Cleanup(keptsettings.SetVendorKey(vendor))
	t.Cleanup(func() {
		_ = keptsettings.Drop("Widget")
		_ = registry.DeleteKey(registry.LOCAL_MACHINE, vendor)
	})
	for range 2 { // the second finds the keys of the first
		if err := keptsettings.Point("Widget", `C:\ProgramData\.widget-update-1`); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{vendor, vendor + `\Widget`} {
		if got := access(t, path); got != "O:BAD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KR;;;BU)" {
			t.Errorf("%s has %s", path, got)
		}
	}
}

// They may see that there is a record, and learn nothing from it.
func TestAnOrdinaryUserIsToldToBeAdministrator(t *testing.T) {
	service, _ := kept(t)
	windowstest.AsAnotherUser(t, func() {
		env, err := winservice.InstalledEnvironment(service)
		if env != nil || !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), "as administrator") {
			t.Errorf("InstalledEnvironment = %q, %v; want no permission, and how to go on", env, err)
		}
		if err = keptsettings.Drop(service); err == nil {
			t.Error("another user removed the record")
		}
	})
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

func TestOnlyAdministratorsReadTheNotedSettings(t *testing.T) {
	noted := ownVendorKey(t) + `\ServiceKept`
	const first, second = "first", "second"
	// A key that is there already, and that everybody can read.
	if err := keptsettings.Note(first, nil); err != nil {
		t.Fatal(err)
	}
	open, err := windows.SecurityDescriptorFromString("O:BAD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KR;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	owner, _, ownerErr := open.Owner()
	dacl, _, daclErr := open.DACL()
	if err = errors.Join(ownerErr, daclErr, windows.SetNamedSecurityInfo(`MACHINE\`+noted, windows.SE_REGISTRY_KEY,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil)); err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{first, second} {
		if err := keptsettings.Note(service, []byte(service)); err != nil {
			t.Fatal(err)
		}
	}
	windowstest.AsAnotherUser(t, func() {
		if data, err := keptsettings.Noted(first); err == nil {
			t.Errorf("another user reads %q", data)
		}
	})
	if err := keptsettings.DropNoted(first); err != nil {
		t.Fatal(err)
	}
	if data, err := keptsettings.Noted(second); string(data) != second || err != nil {
		t.Errorf("the other service's = %q, %v", data, err)
	}
	for range 2 {
		if err := keptsettings.DropNoted(second); err != nil {
			t.Fatal(err)
		}
	}
}

// Windows removes a service in its own time, which can be after its key was opened. The
// notes about it go all the same, and stay after any other failure.
func TestNotesGoWithAServiceThatIsRemovedMeanwhile(t *testing.T) {
	path := ownVendorKey(t) + "-service"
	const service = "Widget"
	if err := keptsettings.Note(service, []byte("settings")); err != nil {
		t.Fatal(err)
	}
	denied := func() error { return windows.ERROR_ACCESS_DENIED }
	if err := keptsettings.DropNotedAfter(service, denied); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("DropNoted = %v, want the settings' error", err)
	}
	if data, err := keptsettings.Noted(service); string(data) != "settings" || err != nil {
		t.Fatalf("the notes after a failure = %q, %v", data, err)
	}
	removed := func() error {
		key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, path, registry.ALL_ACCESS)
		if err != nil {
			t.Fatal(err)
		}
		defer key.Close()
		if err = keptsettings.FlushOpenService(key); err != nil {
			t.Errorf("a service that is there: %v", err)
		}
		if err = registry.DeleteKey(registry.LOCAL_MACHINE, path); err != nil {
			t.Fatal(err)
		}
		return keptsettings.FlushOpenService(key)
	}
	if err := keptsettings.DropNotedAfter(service, removed); err != nil {
		t.Errorf("DropNoted = %v", err)
	}
	if data, err := keptsettings.Noted(service); data != nil || err != nil {
		t.Errorf("the notes stayed: %q, %v", data, err)
	}
}
