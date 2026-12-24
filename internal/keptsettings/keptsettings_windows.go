// SPDX-License-Identifier: BUSL-1.1

package keptsettings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

const (
	vendorKey = `SOFTWARE\MustardSeedNetworks`
	valueName = "UpdateFolder"
	// keyAccess lets SYSTEM and administrators write, others read, and inherits
	// nothing.
	keyAccess = "O:BAD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KR;;;BU)"
)

var procRegFlushKey = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegFlushKey")

// Point names folder as the one with the settings of service, and is on the disk
// when it returns.
func Point(service, folder string) error {
	if service == "" {
		return nil
	}
	if err := point(service, folder); err != nil {
		return fmt.Errorf(`record the update's folder in HKLM\%s\%s: %w`, vendorKey, service, err)
	}
	return nil
}

func point(service, folder string) error {
	vendor, err := createKey(registry.LOCAL_MACHINE, vendorKey)
	if err != nil {
		return err
	}
	defer vendor.Close()
	// One that somebody else made may still be open for writing.
	if err = registry.DeleteKey(vendor, service); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	key, err := createKey(vendor, service)
	if err != nil {
		return err
	}
	defer key.Close()
	if err = key.SetStringValue(valueName, folder); err != nil {
		return err
	}
	if code, _, _ := procRegFlushKey.Call(uintptr(key)); code != 0 {
		return windows.Errno(code)
	}
	return nil
}

func createKey(parent registry.Key, name string) (registry.Key, error) {
	sd, err := windows.SecurityDescriptorFromString(keyAccess)
	if err != nil {
		return 0, err
	}
	owner, _, ownerErr := sd.Owner()
	dacl, _, daclErr := sd.DACL()
	if err = errors.Join(ownerErr, daclErr); err != nil {
		return 0, err
	}
	key, _, err := registry.CreateKey(parent, name, registry.ALL_ACCESS|registry.WOW64_64KEY)
	if err != nil {
		return 0, err
	}
	err = windows.SetSecurityInfo(windows.Handle(key), windows.SE_REGISTRY_KEY,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil)
	if err != nil {
		return 0, errors.Join(err, key.Close())
	}
	return key, nil
}

// Forget removes what [Point] recorded, if it is folder.
func Forget(service, folder string) error {
	named, err := read(service)
	if err != nil || !strings.EqualFold(named, folder) {
		return err
	}
	return registry.DeleteKey(registry.LOCAL_MACHINE, vendorKey+`\`+service)
}

// read is empty when nothing is recorded, or somebody else may have written it.
func read(service string) (string, error) {
	if service == "" {
		return "", nil
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, vendorKey+`\`+service,
		registry.QUERY_VALUE|windows.READ_CONTROL|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer key.Close()
	sd, err := windows.GetSecurityInfo(windows.Handle(key), windows.SE_REGISTRY_KEY,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	if access := strings.Replace(sd.String(), "D:PAI", "D:P", 1); access != keyAccess {
		slog.Warn("ignoring a record of an update's folder that others may have written",
			"event", "update.folder_record_ignored", "key", `HKLM\`+vendorKey+`\`+service, "access", access)
		return "", nil
	}
	folder, _, err := key.GetStringValue(valueName)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	return folder, err
}

// Folder is the folder with the settings of service, or empty. A record that
// outlived its folder is removed. An error means that there may be one.
func Folder(service string) (string, error) {
	folder, err := read(service)
	if err != nil || folder == "" {
		return "", cannotTell(service, err)
	}
	_, err = os.Lstat(filepath.Join(folder, FileName))
	if !errors.Is(err, fs.ErrNotExist) {
		return folder, cannotTell(service, err)
	}
	// Where it was has to be there, or its disk may only be missing.
	if _, err = os.ReadDir(filepath.Dir(folder)); err != nil {
		return "", cannotTell(service, err)
	}
	_ = Forget(service, folder) // the next elevated run can
	return "", nil
}

// Environment is what the settings in that folder say. Only administrators may
// have written them.
func Environment(service string) ([]string, error) {
	folder, err := Folder(service)
	if err != nil || folder == "" {
		return nil, err
	}
	file, err := securedir.OpenFile(filepath.Join(folder, FileName), os.O_RDONLY, securedir.Options{})
	if err != nil {
		return nil, cannotTell(service, err)
	}
	defer file.Close()
	var kept Settings
	if err = json.NewDecoder(io.LimitReader(file, MaxBytes)).Decode(&kept); err != nil {
		return nil, cannotTell(service, err)
	}
	return kept.Environment, nil
}

func cannotTell(service string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("read the settings of the %s service that an unfinished update keeps: %w. "+
		"Run the command as administrator, with the disk of the service's data connected. If you know that "+
		`no update is unfinished, delete the key HKLM\%s\%s first`, service, err, vendorKey, service)
}
