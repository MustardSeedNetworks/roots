// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Whatever was removed, there is no trial after it, also for the next process, and
// a key can be entered.
func TestThereIsNoTrialAfterARemoval(t *testing.T) {
	t.Parallel()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	policy := internalTestPolicy()
	_, code, _ := policy.FeaturesForTier(policy.TrialTier)
	key := func(expires time.Time) string {
		return internalTestKey(t, priv, Payload{
			Version: payloadVersion, Product: policy.ProductName, Serial: "TEST123",
			Code: code, Tier: policy.TrialTier, ExpiresAt: expires.Unix(),
		})
	}
	good := key(time.Now().Add(time.Hour))

	for name, before := range map[string]func(t *testing.T, m *Manager){
		"trial": func(t *testing.T, m *Manager) {
			if res := m.StartTrial(); !res.Success {
				t.Fatalf("StartTrial: %+v", res)
			}
		},
		"trial that ended": func(t *testing.T, m *Manager) {
			mustSave(t, m, ActivationState{IsTrialMode: true, TrialStartedAt: time.Now().AddDate(0, -2, 0)})
		},
		"key": func(t *testing.T, m *Manager) {
			if res := m.Activate(good); !res.Success {
				t.Fatalf("Activate: %+v", res)
			}
		},
		"key that ended": func(t *testing.T, m *Manager) {
			mustSave(t, m, ActivationState{LicenseKey: key(time.Now().Add(-time.Hour))})
		},
		"damaged file": func(t *testing.T, m *Manager) {
			if writeErr := os.WriteFile(filepath.Join(m.configDir, policy.LicenseFileName), []byte("x"), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			open := func() *Manager {
				m, openErr := NewManagerWithDir(NewVerifier(pub, policy), policy, dir, mustCurrentUserTrust(t))
				if openErr != nil {
					t.Fatal(openErr)
				}
				return m
			}
			before(t, open())
			m := open()
			if removeErr := m.Deactivate(); removeErr != nil {
				t.Fatal(removeErr)
			}
			for who, m := range map[string]*Manager{"the same process": m, "the next": open()} {
				if m.LoadStatus() != StatusMissing || m.LoadError() != nil || m.GetState() != nil || m.IsActivated() {
					t.Errorf("%s: not without a license: %s, %v", who, m.LoadStatus(), m.LoadError())
				}
				if res := m.StartTrial(); m.TrialAvailable() || res.Success || res.Reason != ReasonTrialUsed || res.Hint == "" {
					t.Errorf("%s: a trial: %+v", who, res)
				}
			}

			if removeErr := open().Deactivate(); removeErr != nil || open().TrialAvailable() {
				t.Errorf("a second removal brought a trial: %v", removeErr)
			}
			if m = open(); !m.Activate(good).Success || !open().IsActivated() {
				t.Error("a key was refused")
			}
			if removeErr := open().Deactivate(); removeErr != nil || open().TrialAvailable() {
				t.Errorf("removing that key brought a trial: %v", removeErr)
			}
		})
	}
}

func mustSave(t *testing.T, m *Manager, state ActivationState) {
	t.Helper()
	state.DeviceHash = m.fingerprint.Hash()
	if err := m.saveState(&state); err != nil {
		t.Fatal(err)
	}
}

func TestARemovalWithoutALicenseLeavesTheTrial(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m, err := NewManagerWithDir(NewVerifier(nil, internalTestPolicy()), internalTestPolicy(), dir, mustCurrentUserTrust(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Deactivate(); err != nil {
		t.Fatal(err)
	}
	if !m.TrialAvailable() || !m.StartTrial().Success {
		t.Error("no trial on a device that never had one")
	}
}

// The file must not go when the record cannot take its place. Here a directory is
// in the way.
func TestNothingIsRemovedWithoutTheRecord(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	policy := internalTestPolicy()
	m, err := NewManagerWithDir(NewVerifier(nil, policy), policy, dir, mustCurrentUserTrust(t))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, policy.LicenseFileName)
	if err = os.MkdirAll(filepath.Join(file, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = m.Deactivate(); err == nil {
		t.Error("reported as removed")
	}
	if _, err = os.Lstat(file); err != nil {
		t.Errorf("gone: %v", err)
	}
}

func TestAFileThatIsAlmostTheRecordIsDamaged(t *testing.T) {
	t.Parallel()
	policy := internalTestPolicy()
	for name, content := range map[string]string{
		"newline at the end": removedRecord + "\n",
		"byte order mark":    "\ufeff" + removedRecord,
		"spaces":             `{ "removed": true }`,
		"half of it":         removedRecord[:len(removedRecord)/2],
		"empty":              "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, policy.LicenseFileName), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			m, err := NewManagerWithDir(NewVerifier(nil, policy), policy, dir, mustCurrentUserTrust(t))
			if err != nil {
				t.Fatal(err)
			}
			if m.LoadStatus() != StatusMalformed || m.TrialAvailable() || m.StartTrial().Success {
				t.Errorf("read as %s, trial %v", m.LoadStatus(), m.TrialAvailable())
			}
		})
	}
}

// A release from before the record decrypts the file at once.
func TestAnEarlierReleaseCannotReadTheRecord(t *testing.T) {
	t.Parallel()
	m := &Manager{fingerprint: &DeviceFingerprint{}, policy: internalTestPolicy()}
	if _, err := m.decrypt([]byte(removedRecord)); err == nil {
		t.Error("it reads the record")
	}
}

// The seal of a license depends on the machine ID. A device without a license must
// not be told that its license is from another machine once that ID is new.
func TestTheRecordCanBeReadUnderAnotherMachineID(t *testing.T) {
	t.Parallel()
	policy := internalTestPolicy()
	m, err := NewManagerWithDir(NewVerifier(nil, policy), policy, t.TempDir(), mustCurrentUserTrust(t))
	if err != nil {
		t.Fatal(err)
	}
	if !m.StartTrial().Success {
		t.Fatal("no trial")
	}
	if err = m.Deactivate(); err != nil {
		t.Fatal(err)
	}
	m.fingerprint, m.removed = &DeviceFingerprint{machineID: "new"}, false
	if status, loadErr := m.loadState(); status != StatusMissing || loadErr != nil || !m.removed {
		t.Errorf("read as %s: %v", status, loadErr)
	}
}
