// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/MustardSeedNetworks/roots/internal/rootstore"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// msiProc is a function of the Windows Installer library.
func msiProc(name string) *windows.LazyProc { return windows.NewLazySystemDLL("msi.dll").NewProc(name) }

// productCodeLength is a braced GUID and its terminator.
const productCodeLength = 39

// msiPackage is the product's package in Windows Installer.
type msiPackage struct{ upgradeCode string }

// packageAt returns the product's package if exe is where it installs, and otherwise
// nil and no error.
func packageAt(p WindowsPackage, exe string) (installer, error) {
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
	return msiPackage{upgradeCode: "{" + p.UpgradeCode + "}"}, nil
}

// installerFor returns the package that owns exe: nil, and no error, when the
// product ships none, none is installed, or exe is not where it installs.
func installerFor(p WindowsPackage, exe string) (installer, error) {
	pkg, err := packageAt(p, exe)
	if err != nil || pkg == nil {
		return nil, err
	}
	installed, err := pkg.Installed()
	// Between two packages of an update that was cut off, none is on record.
	if err != nil || len(installed) == 0 && !exists(programRecordPath(exe)) {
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

const (
	// msiFeature is the feature of every product's package that holds its program.
	msiFeature = "Main"
	// INSTALLSTATE_LOCAL and INSTALLSTATE_DEFAULT.
	msiStateLocal   = 3
	msiStateDefault = 5
)

// Local asks for the state of the product and that of the feature with the program.
func (msiPackage) Local(code string) (bool, error) {
	codePtr, err := windows.UTF16PtrFromString(code)
	if err != nil {
		return false, err
	}
	featurePtr, err := windows.UTF16PtrFromString(msiFeature)
	if err != nil {
		return false, err
	}
	product, _, _ := msiProc("MsiQueryProductStateW").Call(uintptr(unsafe.Pointer(codePtr)))
	feature, _, _ := msiProc("MsiQueryFeatureStateW").Call(uintptr(unsafe.Pointer(codePtr)), uintptr(unsafe.Pointer(featurePtr)))
	// An INSTALLSTATE has 32 bits, and what the rest of the register holds is undefined.
	return product&math.MaxUint32 == msiStateDefault && feature&math.MaxUint32 == msiStateLocal, nil
}

// Working looks for the mutex that Windows Installer has while it changes the computer.
func (msiPackage) Working() (bool, error) {
	name, err := windows.UTF16PtrFromString(`Global\_MSIExecute`)
	if err != nil {
		return false, err
	}
	mutex, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ask whether Windows Installer is working: %w", err)
	}
	return true, windows.CloseHandle(mutex)
}

// Installed lists the product's packages.
func (p msiPackage) Installed() ([]string, error) {
	upgrade, err := windows.UTF16PtrFromString(p.upgradeCode)
	if err != nil {
		return nil, err
	}
	related := msiProc("MsiEnumRelatedProductsW")
	return relatedProducts(func(index uintptr, code *uint16) windows.Errno {
		status, _, _ := related.Call(uintptr(unsafe.Pointer(upgrade)), 0, index, uintptr(unsafe.Pointer(code)))
		return windows.Errno(status)
	})
}

// relatedProducts asks product for one code after another. Windows Installer
// keeps its place in the list per thread: a goroutine that moved to another one
// between two calls would be told that the parameter is incorrect.
func relatedProducts(product func(index uintptr, code *uint16) windows.Errno) ([]string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var codes []string
	for index := uintptr(0); ; index++ {
		var code [productCodeLength]uint16
		switch status := product(index, &code[0]); status {
		case windows.ERROR_SUCCESS:
			codes = append(codes, windows.UTF16ToString(code[:]))
		case windows.ERROR_NO_MORE_ITEMS:
			return codes, nil
		default:
			return nil, fmt.Errorf("list the installed packages: %w", status)
		}
	}
}

func (msiPackage) Property(code, name string) (string, error) { return productInfo(code, name) }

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

// Parts reads the registry, where Windows keeps all three.
func (msiPackage) Parts(name, certificate string) ([]string, error) {
	var parts []string
	err := withKey(`SOFTWARE\Microsoft\Windows NT\CurrentVersion\Schedule\TaskCache\Tree`, func(key registry.Key) error {
		tasks, err := key.ReadSubKeyNames(-1)
		for _, task := range tasks {
			if strings.HasPrefix(task, name+" ") {
				parts = append(parts, "scheduled task "+task)
			}
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list the scheduled tasks: %w", err)
	}
	err = withKey(`SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\FirewallRules`, func(key registry.Key) error {
		ids, err := key.ReadValueNames(-1)
		for _, id := range ids {
			rule, _, valueErr := key.GetStringValue(id)
			if valueErr == nil && isRuleOf(rule, name) && !slices.Contains(parts, firewallPart) {
				parts = append(parts, firewallPart)
			}
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list the firewall rules: %w", err)
	}
	thumbprint, err := rootstore.Trusted(func(der []byte) bool { return httpserver.Fingerprint(der) == certificate })
	if err != nil {
		return nil, fmt.Errorf("list the trusted certificates: %w", err)
	}
	if thumbprint != "" {
		parts = append(parts, certificatePart)
	}
	return parts, nil
}

func withKey(path string, read func(registry.Key) error) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path,
		registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer key.Close()
	return read(key)
}

// isRuleOf reports whether rule is one that the package of the product called name
// adds. Its name begins with the product's.
func isRuleOf(rule, name string) bool { return strings.Contains(rule, "|Name="+name+" ") }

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
