// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

const (
	hashLength      = 16 // First 16 hex characters (64 bits of entropy).
	hashLabel       = "mustardseed-license-v1"
	machineIDPath   = "/etc/machine-id"
	machineIDLength = 32 // machine-id(5): 128-bit ID as lowercase hex.
	machineGUIDKey  = `SOFTWARE\Microsoft\Cryptography`
)

// DeviceFingerprint identifies the host a license is bound to: by the operating
// system's own machine identity and nothing else. An address or a name changes in
// normal use, and a license must not end with it (#843).
type DeviceFingerprint struct {
	machineID string
	Platform  string
}

// fingerprintCache keeps the first successful fingerprint. A failed probe is
// not cached, so a later call can still produce the real identity.
type fingerprintCache struct {
	mu          sync.Mutex
	ok          bool
	fingerprint DeviceFingerprint
}

func (c *fingerprintCache) get(generate func() (DeviceFingerprint, error)) (*DeviceFingerprint, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ok {
		fp, err := generate()
		if err != nil {
			return nil, err
		}
		c.fingerprint, c.ok = fp, true
	}
	result := c.fingerprint
	return &result, nil
}

var processFingerprint fingerprintCache

// GenerateFingerprint returns this host's fingerprint, read once per process. A
// host without a machine identity is an error rather than a substitute: a daemon
// that adopted another valid-looking identity would silently lose its activation.
func GenerateFingerprint() (*DeviceFingerprint, error) {
	return processFingerprint.get(generateFingerprint)
}

func generateFingerprint() (DeviceFingerprint, error) {
	id, err := machineID()
	if err != nil {
		return DeviceFingerprint{}, err
	}
	return DeviceFingerprint{machineID: id, Platform: runtime.GOOS}, nil
}

// Hash returns a 16-character hash of the fingerprint, keyed with the machine ID as
// machine-id(5) asks, so that it matches nothing another program shows for this
// host. The machine ID itself is never shown.
func (fp *DeviceFingerprint) Hash() string {
	mac := hmac.New(sha256.New, []byte(fp.machineID))
	mac.Write([]byte(hashLabel + "|" + fp.Platform))
	return strings.ToUpper(hex.EncodeToString(mac.Sum(nil))[:hashLength])
}

// readMachineID returns the systemd machine ID, which is world-readable and
// stable for the life of the install.
func readMachineID(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", noIdentity(ReasonMachineIDUnreadable,
			path+" cannot be read, so a license cannot be bound to this host.", err)
	}
	id := strings.TrimSpace(string(data))
	if id == "" {
		return "", noIdentity(ReasonNoMachineID,
			path+" is missing or empty, so a license cannot be bound to this host.", nil)
	}
	if len(id) != machineIDLength || strings.Trim(id, "0123456789abcdef") != "" || strings.Trim(id, "0") == "" {
		return "", noIdentity(ReasonNoMachineID, path+" does not hold a machine ID (32 lowercase hex digits, "+
			"not all 0), so a license cannot be bound to this host.", nil)
	}
	return id, nil
}

var machineGUIDForm = regexp.MustCompile(`^[0-9A-F]{8}(-[0-9A-F]{4}){3}-[0-9A-F]{12}$`)

// checkMachineGUID returns value in capitals if it is a GUID, and not all 0.
func checkMachineGUID(value string) (string, error) {
	id := strings.ToUpper(value)
	if !machineGUIDForm.MatchString(id) || strings.Trim(id, "0-") == "" {
		return "", noIdentity(ReasonNoMachineGUID, "MachineGuid in HKLM\\"+machineGUIDKey+
			" is not a GUID, so a license cannot be bound to this computer.", nil)
	}
	return id, nil
}

// noIdentity is a host without a machine identity. Its text has the cause and the
// next step too, for the log.
func noIdentity(reason Reason, message string, cause error) error {
	if cause != nil {
		return fmt.Errorf("%w (%w) %s", reject(reason, message, cause), cause, reason.Hint())
	}
	return fmt.Errorf("%w %s", reject(reason, message, nil), reason.Hint())
}
