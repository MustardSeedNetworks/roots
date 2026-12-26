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
			file := filepath.Join(dir, internalTestPolicy().LicenseFileName)
			before, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}

			m = newTestManager(t, verifier, dir)
			if m.LoadStatus() != tc.status || !errors.Is(m.LoadError(), tc.err) {
				t.Fatalf("read as %s, %v; want %s, %v", m.LoadStatus(), m.LoadError(), tc.status, tc.err)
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
			if after, readErr := os.ReadFile(file); readErr != nil || string(after) != string(before) {
				t.Errorf("the file changed: %v", readErr)
			}

			if res := m.Activate(token); !res.Success {
				t.Fatalf("Activate = %+v", res)
			}
			if got := unreadStates(t, dir); len(got) != 1 || got[0] != string(before) {
				t.Errorf("kept %d files, want the one from before", len(got))
			}
			if !newTestManager(t, verifier, dir).IsActivated() || !m.Activate(token).Success || len(unreadStates(t, dir)) != 1 {
				t.Error("not activated for good, or a usable state was kept as well")
			}
		})
	}
}

// The old state must be back where it was if the new one cannot be saved.
func TestAnUnusableStateStaysIfNoneTakesItsPlace(t *testing.T) {
	t.Parallel()
	pub, _ := internalTestKeyPair(t)
	dir := t.TempDir()
	m := newTestManager(t, NewVerifier(pub, internalTestPolicy()), dir)
	sealState(t, m, `{"format":2}`)
	m = newTestManager(t, NewVerifier(pub, internalTestPolicy()), dir)
	file := filepath.Join(dir, internalTestPolicy().LicenseFileName)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	// JSON has no year above 9999, so this state cannot be saved.
	if err = m.replaceUnusable(&ActivationState{ActivatedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}); err == nil {
		t.Fatal("saved")
	}
	after, err := os.ReadFile(file)
	if err != nil || string(after) != string(before) || len(unreadStates(t, dir)) != 0 {
		t.Errorf("not as before: %v, %d files beside it", err, len(unreadStates(t, dir)))
	}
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
