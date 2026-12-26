// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"crypto/rand"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// bootKey is a key that is gone after a restart. Only administrators can write there.
const (
	bootKey   = `SOFTWARE\MustardSeedNetworks boot`
	bootValue = "Id"
	// optionVolatile keeps a key in memory only. The registry package cannot ask for it.
	optionVolatile = 1
)

var procRegCreateKeyEx = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegCreateKeyExW")

// bootID changes with every restart of the computer. Windows gives a start no name, so the
// first who asks makes one up. A shutdown with fast startup may keep it.
func bootID() (string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, bootKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err == nil {
		id, _, readErr := key.GetStringValue(bootValue)
		if err = errors.Join(readErr, key.Close()); err == nil {
			return id, nil
		}
	}
	if !errors.Is(err, registry.ErrNotExist) {
		return "", fmt.Errorf("read the name of this start of the computer: %w", err)
	}
	if key, err = createVolatile(bootKey); err != nil {
		return "", fmt.Errorf("name this start of the computer: %w", err)
	}
	id := rand.Text()
	return id, errors.Join(key.SetStringValue(bootValue, id), key.Close())
}

func createVolatile(path string) (registry.Key, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var key windows.Handle
	code, _, _ := procRegCreateKeyEx.Call(uintptr(registry.LOCAL_MACHINE), uintptr(unsafe.Pointer(name)), 0, 0,
		optionVolatile, registry.SET_VALUE|registry.WOW64_64KEY, 0, uintptr(unsafe.Pointer(&key)), 0)
	if code != 0 {
		return 0, windows.Errno(code)
	}
	return registry.Key(key), nil
}
