// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
)

// sealState writes plain as the state file of this device, as any release would seal it.
func sealState(t *testing.T, m *Manager, plain string) {
	t.Helper()
	sealed, err := m.encrypt([]byte(plain))
	if err == nil {
		err = m.writeState(sealed)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func newTestManager(t *testing.T, v *Verifier, dir string) *Manager {
	t.Helper()
	m, err := NewManagerWithDir(v, internalTestPolicy(), dir, mustCurrentUserTrust(t))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The state lies outside the data directory, so going back to an earlier release leaves
// it as the later one wrote it.
func TestStateOfALaterRelease(t *testing.T) {
	t.Parallel()
	pub, priv := internalTestKeyPair(t)
	verifier := NewVerifier(pub, internalTestPolicy())
	token := internalSignToken(t, priv, 2, time.Now().Add(30*day).Unix())
	for name, tc := range map[string]struct {
		numbers string
		status  LoadStatus
		err     error
	}{
		"as 0.80.0 writes it":             {``, StatusLoaded, nil},
		"later, readable":                 {`"format":2,"readable_from":1,"seats":5,`, StatusLoaded, nil},
		"later":                           {`"format":2,"readable_from":2,"seats":5,`, StatusUnreadable, fileformat.ErrNewer},
		"field without a later number":    {`"seats":5,`, StatusMalformed, fileformat.ErrUnreadable},
		"a number that is none":           {`"format":"two",`, StatusMalformed, fileformat.ErrUnreadable},
		"later, without the older number": {`"format":2,`, StatusUnreadable, fileformat.ErrNewer},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			m := newTestManager(t, verifier, dir)
			sealState(t, m, `{`+tc.numbers+`"licenseKey":"`+token+`","deviceHash":"`+m.fingerprint.Hash()+
				`","tier":2,"activatedAt":"2026-12-01T10:00:00Z","lastValidatedAt":"2026-12-01T10:00:00Z",`+
				`"expiresAt":"0001-01-01T00:00:00Z","isTrialMode":false,"features":["feat_a"]}`)
			before := readState(t, dir)

			m = newTestManager(t, verifier, dir)
			if m.LoadStatus() != tc.status || !errors.Is(m.LoadError(), tc.err) {
				t.Fatalf("read as %s, %v; want %s, %v", m.LoadStatus(), m.LoadError(), tc.status, tc.err)
			}
			if rejected, ok := errors.AsType[*RejectError](m.LoadError()); errors.Is(tc.err, fileformat.ErrNewer) &&
				(!ok || rejected.Reason != ReasonNewerVersion) {
				t.Errorf("reported as %v", m.LoadError())
			}
			if m.IsActivated() != (tc.err == nil) {
				t.Errorf("activated: %v", m.IsActivated())
			}
			if tc.err == nil {
				if !m.CheckIn().Success || !newTestManager(t, verifier, dir).IsActivated() {
					t.Error("saved by this release, it cannot be read again")
				}
				return
			}
			if m.StartTrial().Success || m.CheckIn().Success {
				t.Error("a trial or a check-in replaced it")
			}
			if readState(t, dir) != before {
				t.Error("the file changed")
			}

			if res := m.Activate(token); !res.Success {
				t.Fatalf("Activate = %+v", res)
			}
			if got := unreadStates(t, dir); len(got) != 1 || got[0] != before {
				t.Errorf("kept %d files, want the one from before", len(got))
			}
			if !newTestManager(t, verifier, dir).IsActivated() || !m.Activate(token).Success || len(unreadStates(t, dir)) != 1 {
				t.Error("not activated for good, or a usable state was kept as well")
			}
		})
	}
}

// Nothing may be left beside the old state if the new one cannot be saved.
func TestAnUnusableStateStaysIfNoneTakesItsPlace(t *testing.T) {
	t.Parallel()
	pub, _ := internalTestKeyPair(t)
	dir := t.TempDir()
	verifier := NewVerifier(pub, internalTestPolicy())
	sealState(t, newTestManager(t, verifier, dir), `{"format":2}`)
	m := newTestManager(t, verifier, dir)
	before := readState(t, dir)

	// JSON has no year above 9999, so this state cannot be saved.
	if err := m.replaceUnusable(&ActivationState{ActivatedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}); err == nil {
		t.Fatal("saved")
	}
	if readState(t, dir) != before || len(unreadStates(t, dir)) != 0 {
		t.Errorf("not as before, %d files beside it", len(unreadStates(t, dir)))
	}
}

// The page has to show what is in the file, whichever step of saving it failed.
func TestAFailedSaveGoesOnWithTheFile(t *testing.T) {
	t.Parallel()
	pub, priv := internalTestKeyPair(t)
	verifier := NewVerifier(pub, internalTestPolicy())
	for name, inPlace := range map[string]bool{"before the file was there": false, "after": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			sealState(t, newTestManager(t, verifier, dir), `{"format":2}`)
			m := newTestManager(t, verifier, dir)
			state := &ActivationState{
				LicenseKey: internalSignToken(t, priv, 2, 0), DeviceHash: m.fingerprint.Hash(), ActivatedAt: time.Now(),
			}
			if inPlace {
				if err := m.saveState(state); err != nil {
					t.Fatal(err)
				}
			}
			res := m.notSaved(state, errors.New("disk"))
			if res.Success || strings.HasPrefix(res.Message, "The license was saved, but") != inPlace {
				t.Errorf("result: %+v", res)
			}
			if m.IsActivated() != inPlace || newTestManager(t, verifier, dir).IsActivated() != inPlace {
				t.Errorf("activated %v, after a start %v, want %v",
					m.IsActivated(), newTestManager(t, verifier, dir).IsActivated(), inPlace)
			}
		})
	}
}

// Who removes a license wants none to stay, whether this release can read it or not.
func TestRemovingLeavesNoOlderLicense(t *testing.T) {
	t.Parallel()
	pub, priv := internalTestKeyPair(t)
	verifier := NewVerifier(pub, internalTestPolicy())
	for name, activate := range map[string]bool{"of a later release": false, "kept before": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			sealState(t, newTestManager(t, verifier, dir), `{"format":2}`)
			other := filepath.Join(dir, "other"+fileformat.UnreadMark+"x")
			if err := os.WriteFile(other, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			m := newTestManager(t, verifier, dir)
			if activate && !m.Activate(internalSignToken(t, priv, 2, 0)).Success {
				t.Fatal("not activated")
			}
			if err := m.Deactivate(); err != nil {
				t.Fatal(err)
			}
			if readState(t, dir) != removedRecord || len(unreadStates(t, dir)) != 1 {
				t.Errorf("the state is %q with %d files beside it, want the record and the file of somebody else",
					readState(t, dir), len(unreadStates(t, dir)))
			}
		})
	}
}

// These are the states as roots 0.1.0 wrote them, and Seed before that.
func TestStatesOfTheFirstRelease(t *testing.T) {
	t.Parallel()
	pub, priv := internalTestKeyPair(t)
	verifier := NewVerifier(pub, internalTestPolicy())
	started := time.Now().Add(-day).Format(time.RFC3339Nano)
	for name, tc := range map[string]struct {
		state string
		trial bool
	}{
		"license": {`{"licenseKey":"` + internalSignToken(t, priv, 2, 0) + `","deviceHash":"DEVICE","tier":2,` +
			`"activatedAt":"2026-07-10T10:00:00.123456789Z","lastValidatedAt":"2026-07-10T10:00:00.123456789Z",` +
			`"expiresAt":"0001-01-01T00:00:00Z","isTrialMode":false,"features":["feat_a"]}`, false},
		"trial": {`{"licenseKey":"","deviceHash":"DEVICE","tier":2,"activatedAt":"0001-01-01T00:00:00Z",` +
			`"lastValidatedAt":"0001-01-01T00:00:00Z","expiresAt":"0001-01-01T00:00:00Z","trialStartedAt":"` + started +
			`","isTrialMode":true,"features":["feat_a"]}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			m := newTestManager(t, verifier, dir)
			sealState(t, m, strings.Replace(tc.state, "DEVICE", m.fingerprint.Hash(), 1))
			m = newTestManager(t, verifier, dir)
			if m.LoadStatus() != StatusLoaded || !m.IsActivated() || m.IsTrialValid() != tc.trial {
				t.Errorf("read as %s (%v), activated %v, trial %v", m.LoadStatus(), m.LoadError(), m.IsActivated(), m.IsTrialValid())
			}
		})
	}
}

func readState(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, internalTestPolicy().LicenseFileName))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func unreadStates(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, entry := range entries {
		if strings.Contains(entry.Name(), fileformat.UnreadMark) {
			data, readErr := os.ReadFile(filepath.Join(dir, entry.Name()))
			if readErr != nil {
				t.Fatal(readErr)
			}
			found = append(found, string(data))
		}
	}
	return found
}
