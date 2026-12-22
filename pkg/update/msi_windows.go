// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// msiProc is a function of the Windows Installer library.
func msiProc(name string) *windows.LazyProc { return windows.NewLazySystemDLL("msi.dll").NewProc(name) }

// productCodeLength is a braced GUID and its terminator.
const productCodeLength = 39

// msiPackage is the product's package in Windows Installer.
type msiPackage struct{ upgradeCode string }

// installerFor returns the package that owns exe: nil, and no error, when the
// product ships none, none is installed, or exe is not where it installs.
func installerFor(p WindowsPackage, exe string) (installer, error) {
	if p.UpgradeCode == "" {
		return nil, nil
	}
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
	if err != nil {
		return nil, fmt.Errorf("locate Program Files: %w", err)
	}
	if !strings.EqualFold(filepath.Dir(exe), filepath.Join(programs, p.InstallDir)) {
		return nil, nil
	}
	pkg := msiPackage{upgradeCode: "{" + p.UpgradeCode + "}"}
	installed, err := pkg.Installed()
	if err != nil || len(installed) == 0 {
		return nil, err
	}
	return pkg, nil
}

func (msiPackage) Command() (string, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", fmt.Errorf("locate msiexec.exe: %w", err)
	}
	return filepath.Join(system, "msiexec.exe"), nil
}

func (p msiPackage) Installed() ([]string, error) {
	upgrade, err := windows.UTF16PtrFromString(p.upgradeCode)
	if err != nil {
		return nil, err
	}
	related := msiProc("MsiEnumRelatedProductsW")
	var codes []string
	for index := uintptr(0); ; index++ {
		var code [productCodeLength]uint16
		status, _, _ := related.Call(
			uintptr(unsafe.Pointer(upgrade)), 0, index, uintptr(unsafe.Pointer(&code[0])))
		switch windows.Errno(status) {
		case windows.ERROR_SUCCESS:
			codes = append(codes, windows.UTF16ToString(code[:]))
		case windows.ERROR_NO_MORE_ITEMS:
			return codes, nil
		default:
			return nil, fmt.Errorf("list the installed packages: %w", windows.Errno(status))
		}
	}
}

// FirewallRule reads the value the package records its rule under.
func (p msiPackage) FirewallRule() (bool, error) {
	installed, err := p.Installed()
	if err != nil || len(installed) == 0 {
		return false, err
	}
	publisher, err := productInfo(installed[0], "Publisher")
	if err != nil {
		return false, err
	}
	name, err := productInfo(installed[0], "InstalledProductName")
	if err != nil {
		return false, err
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `Software\`+publisher+`\`+name,
		registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the package's settings: %w", err)
	}
	defer key.Close()
	rule, _, err := key.GetIntegerValue("Firewall")
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return rule == 1, err
}

// productInfo reads one property of an installed product.
func productInfo(code, property string) (string, error) {
	codePtr, err := windows.UTF16PtrFromString(code)
	if err != nil {
		return "", err
	}
	propertyPtr, err := windows.UTF16PtrFromString(property)
	if err != nil {
		return "", err
	}
	var value [windows.MAX_PATH]uint16
	length := uint32(len(value))
	status, _, _ := msiProc("MsiGetProductInfoW").Call(uintptr(unsafe.Pointer(codePtr)), uintptr(unsafe.Pointer(propertyPtr)),
		uintptr(unsafe.Pointer(&value[0])), uintptr(unsafe.Pointer(&length)))
	if windows.Errno(status) != windows.ERROR_SUCCESS {
		return "", fmt.Errorf("read the package's %s: %w", property, windows.Errno(status))
	}
	return windows.UTF16ToString(value[:]), nil
}
