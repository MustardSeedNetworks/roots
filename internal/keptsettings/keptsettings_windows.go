// SPDX-License-Identifier: BUSL-1.1

package keptsettings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// vendorKey must never be the key of a package, SOFTWARE\Mustard Seed Networks\
// with spaces, which gets its rights from the installer.
var vendorKey = `SOFTWARE\MustardSeedNetworks`

const (
	valueName = "UpdateFolder"
	// keyAccess lets SYSTEM and administrators write, others read, and inherits
	// nothing.
	keyAccess = "O:BAD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KR;;;BU)"
	// notedKey is below the vendor's, with one value for each service. Settings may
	// be secret, so only SYSTEM and administrators read them.
	notedKey    = "ServiceKept"
	notedAccess = "O:BAG:SYD:P(A;;KA;;;SY)(A;;KA;;;BA)"
	// stoppedKey has a value for each service that [LeaveStopped] named.
	stoppedKey = "ServiceStopped"
	// notedNowKey has a value for each service that [Note] noted since the computer started.
	notedNowKey = "ServiceKeptNow"
	// signKey has what each service says about its start, and changedKey a value for each
	// that [MarkDataChanged] named.
	signKey    = "ServiceStart"
	changedKey = "ServiceDataChanged"
	// startKey has what [NoteStart] noted.
	startKey = "ServiceStarted"
	// volatile keys are gone when the computer starts again. x/sys has no name for it.
	volatile = 1
	// keyWrites are the rights that change a key, or who may.
	keyWrites = windows.KEY_SET_VALUE | windows.KEY_CREATE_SUB_KEY | windows.KEY_CREATE_LINK | windows.DELETE |
		windows.WRITE_DAC | windows.WRITE_OWNER | windows.GENERIC_WRITE | windows.GENERIC_ALL
)

var (
	advapi32            = windows.NewLazySystemDLL("advapi32.dll")
	procRegCreateKeyExW = advapi32.NewProc("RegCreateKeyExW")
	procRegFlushKey     = advapi32.NewProc("RegFlushKey")
)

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
	vendor, err := openVendorKey()
	if err != nil {
		return err
	}
	defer vendor.Close()
	// One that somebody else made may still be open for writing.
	if err = registry.DeleteKey(vendor, service); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	key, err := createKey(vendor, service, keyAccess, 0)
	if err != nil {
		return err
	}
	defer key.Close()
	if err = key.SetStringValue(valueName, folder); err != nil {
		return err
	}
	return flush(key)
}

// flush writes key's hive to the disk.
func flush(key registry.Key) error {
	if code, _, _ := procRegFlushKey.Call(uintptr(key)); code != 0 {
		return windows.Errno(code)
	}
	return nil
}

// openVendorKey makes the key if it is missing. One that is there keeps its rights,
// which others' keys below it may inherit, and is refused when they are too wide.
func openVendorKey() (registry.Key, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, vendorKey, registry.ALL_ACCESS|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return createKey(registry.LOCAL_MACHINE, vendorKey, keyAccess, 0)
	}
	if err != nil {
		return 0, err
	}
	if err = onlyAdministratorsWrite(key); err != nil {
		return 0, errors.Join(fmt.Errorf(`%w. Open HKLM\%s in the registry editor and correct its owner and permissions, `+
			"so that only SYSTEM and Administrators can change it, and update again", err, vendorKey), key.Close())
	}
	return key, nil
}

// onlyAdministratorsWrite is an error that says who else may change key.
func onlyAdministratorsWrite(key registry.Key) error {
	sd, err := windows.GetSecurityInfo(windows.Handle(key), windows.SE_REGISTRY_KEY,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, ownerErr := sd.Owner()
	dacl, _, daclErr := sd.DACL()
	if err = errors.Join(ownerErr, daclErr); err != nil {
		return err
	}
	if !isAdministrators(owner) {
		return fmt.Errorf("it belongs to %s, not to the administrators", owner)
	}
	if dacl == nil {
		return errors.New("everyone can change it")
	}
	for i := range uint32(dacl.AceCount) {
		var entry *windows.ACCESS_ALLOWED_ACE
		if err = windows.GetAce(dacl, i, &entry); err != nil {
			return err
		}
		if entry.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 || entry.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if entry.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("its access has an entry of type %d, which cannot be judged", entry.Header.AceType)
		}
		who := (*windows.SID)(unsafe.Pointer(&entry.SidStart))
		if entry.Mask&keyWrites != 0 && !isAdministrators(who) {
			return fmt.Errorf("%s can change it", who)
		}
	}
	return nil
}

func isAdministrators(sid *windows.SID) bool {
	return sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)
}

// createKey makes name with its rights from the start. If they were set afterwards,
// a cut in between would leave a key that belongs to the administrator's own
// account, and every later update would refuse it.
func createKey(parent registry.Key, name, access string, options uint32) (registry.Key, error) {
	sd, err := windows.SecurityDescriptorFromString(access)
	if err != nil {
		return 0, err
	}
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: sd}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var key registry.Key
	code, _, _ := procRegCreateKeyExW.Call(uintptr(parent), uintptr(unsafe.Pointer(path)), 0, 0, uintptr(options),
		registry.ALL_ACCESS|registry.WOW64_64KEY,
		uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&key)), 0)
	if code != 0 {
		return 0, windows.Errno(code)
	}
	// Somebody else can have made it meanwhile, with other rights.
	if err = onlyAdministratorsWrite(key); err != nil {
		return 0, errors.Join(err, key.Close())
	}
	return key, nil
}

// Forget removes what [Point] recorded, if it is folder. The service has its own
// settings again by now, or has gone.
func Forget(service, folder string) error {
	named, err := read(service)
	if err != nil || named == "" || !strings.EqualFold(filepath.Clean(named), filepath.Clean(folder)) {
		return err
	}
	// They are in another hive than the record, and Windows writes each out in its own
	// time: after a power cut the record could be gone and the settings not there yet.
	if err = FlushService(service); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("write out the settings of service %s: %w", service, err)
	}
	return Drop(service)
}

// Drop removes whatever [Point] recorded for service, which is being uninstalled:
// what is installed next has settings of its own.
func Drop(service string) error {
	err := registry.DeleteKey(registry.LOCAL_MACHINE, vendorKey+`\`+service)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

// read is empty when nothing is recorded. A record that others can write is an
// error: without it the packaged folder would be taken for the service's.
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
	if err = onlyAdministratorsWrite(key); err != nil {
		return "", err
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
		`no update is unfinished, run this first: reg delete "HKLM\%s\%s" /f`, service, err, vendorKey, service)
}

// Note keeps data, the settings of service while its installer replaces it, and is
// on the disk when it returns.
func Note(service string, data []byte) error {
	if err := untilRestart(notedNowKey, service); err != nil {
		return err
	}
	return keep(notedKey, notedAccess, service, data)
}

// NotedNow is whether [Note] was called for service since the computer started.
func NotedNow(service string) (bool, error) { return sinceStart(notedNowKey, service) }

// keep sets the value of service in one of the vendor's keys.
func keep(in, access, service string, data []byte) error {
	vendor, err := openVendorKey()
	if err != nil {
		return err
	}
	defer vendor.Close()
	key, err := createKey(vendor, in, access, 0)
	if err != nil {
		return err
	}
	defer key.Close()
	// One that was there already keeps the rights it has.
	if err = setAccess(key, access); err != nil {
		return err
	}
	if err = key.SetBinaryValue(service, data); err != nil {
		return err
	}
	return flush(key)
}

func setAccess(key registry.Key, access string) error {
	sd, err := windows.SecurityDescriptorFromString(access)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(windows.Handle(key), windows.SE_REGISTRY_KEY,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// Noted is what [Note] kept for service, or nil.
func Noted(service string) ([]byte, error) { return kept(notedKey, service) }

// kept is what [keep] set, or nil.
func kept(in, service string) ([]byte, error) {
	key, err := open(in, registry.QUERY_VALUE|windows.READ_CONTROL)
	if key == 0 || err != nil {
		return nil, err
	}
	defer key.Close()
	if err = onlyAdministratorsWrite(key); err != nil {
		return nil, err
	}
	data, _, err := key.GetBinaryValue(service)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// NotedAt says where [Note] keeps the settings of service.
func NotedAt(service string) string {
	return fmt.Sprintf(`the value %q of HKLM\%s\%s`, service, vendorKey, notedKey)
}

// DropNoted removes what [Note] kept for service.
// The notes are gone from the disk when it returns.
func DropNoted(service string) error {
	return dropNoted(service, func() error { return FlushService(service) })
}

func dropNoted(service string, flushSettings func() error) error {
	return drop(notedKey, service, flushSettings)
}

// drop removes what [keep] set, once flushSettings has the service's own settings on the
// disk. The key stays, also without a value: the products share it, and another one that
// is about to write there would lose its record with the key.
func drop(in, service string, flushSettings func() error) error {
	key, err := open(in, registry.SET_VALUE)
	if key == 0 || err != nil {
		return err
	}
	defer key.Close()
	// Its settings are in another hive, as in [Forget].
	if err = flushSettings(); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if err = key.DeleteValue(service); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	// Notes that came back after a power cut would undo what is changed from now on.
	return flush(key)
}

// open is 0 for a key that is not there.
func open(in string, access uint32) (registry.Key, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, vendorKey+`\`+in, access|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return 0, nil
	}
	return key, err
}

// LeaveStopped records, until the computer starts again, that service is stopped
// because somebody wanted that. Windows only knows that it has not run yet.
func LeaveStopped(service string) error { return untilRestart(stoppedKey, service) }

// SaySign keeps what service says about its start, until the computer starts again.
func SaySign(service string, sign []byte) error {
	return setUntilRestart(signKey, func(key registry.Key) error { return key.SetBinaryValue(service, sign) })
}

// SaidSign is what [SaySign] kept for service, or nil.
func SaidSign(service string) ([]byte, error) { return kept(signKey, service) }

// DropSign removes what [SaySign] kept for service.
func DropSign(service string) error { return dropUntilRestart(signKey, service) }

// MarkDataChanged records that service is about to change its data in a way that the
// release before it may not be able to use. The record is on the disk when it returns.
func MarkDataChanged(service string) error { return keep(changedKey, keyAccess, service, []byte{1}) }

// DataChanged is whether [MarkDataChanged] recorded service.
func DataChanged(service string) (bool, error) {
	mark, err := kept(changedKey, service)
	return mark != nil, err
}

// NoteStart keeps what an installer notes about the start of service. Every user can read it.
func NoteStart(service string, note []byte) error { return keep(startKey, keyAccess, service, note) }

// StartNote is what [NoteStart] kept for service, or nil.
func StartNote(service string) ([]byte, error) { return kept(startKey, service) }

// DropStartNote removes that note.
func DropStartNote(service string) error {
	return drop(startKey, service, func() error { return nil })
}

// DropDataChanged removes that record.
func DropDataChanged(service string) error {
	return drop(changedKey, service, func() error { return nil })
}

// untilRestart sets a value for service in one of the vendor's keys that go when the
// computer starts again.
func untilRestart(in, service string) error {
	return setUntilRestart(in, func(key registry.Key) error { return key.SetDWordValue(service, 1) })
}

func setUntilRestart(in string, set func(registry.Key) error) error {
	vendor, err := openVendorKey()
	if err != nil {
		return err
	}
	defer vendor.Close()
	key, err := createKey(vendor, in, keyAccess, volatile)
	if err != nil {
		return err
	}
	return errors.Join(set(key), key.Close())
}

// LeftStopped is whether [LeaveStopped] recorded service.
func LeftStopped(service string) (bool, error) { return sinceStart(stoppedKey, service) }

// sinceStart is whether [untilRestart] has set the value.
func sinceStart(in, service string) (bool, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, vendorKey+`\`+in,
		registry.QUERY_VALUE|windows.READ_CONTROL|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	if err = onlyAdministratorsWrite(key); err != nil {
		return false, err
	}
	_, _, err = key.GetIntegerValue(service)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// DropStopped removes what [LeaveStopped] recorded.
func DropStopped(service string) error { return dropUntilRestart(stoppedKey, service) }

// dropUntilRestart removes the value for service. The key goes with the next start of
// the computer.
func dropUntilRestart(in, service string) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, vendorKey+`\`+in, registry.SET_VALUE|registry.WOW64_64KEY)
	if err == nil {
		err = errors.Join(key.DeleteValue(service), key.Close())
	}
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

// FlushService writes the settings of service to the disk. A service that is not there, or
// is removed meanwhile, is [registry.ErrNotExist].
func FlushService(service string) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+service, registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	return errors.Join(flushService(key), key.Close())
}

func flushService(key registry.Key) error {
	err := flush(key)
	if errors.Is(err, windows.ERROR_KEY_DELETED) {
		return registry.ErrNotExist
	}
	return err
}
