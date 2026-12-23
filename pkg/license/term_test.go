// SPDX-License-Identifier: BUSL-1.1

package license_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/license"
)

// One running manager sees the whole term pass, without a restart.
func TestManagerTermRunsOut(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		pub, priv := testKeyPair(t)
		mgr, err := license.NewManagerWithDir(license.NewVerifier(pub, testPolicy()), testPolicy(), t.TempDir(), testTrust(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := mgr.Term().State; got != license.TermNone {
			t.Errorf("without a license: %q", got)
		}

		key := signToken(t, priv, "testprod", "9001", "SER1", 2, time.Now().Add(40*24*time.Hour).Unix())
		if res := mgr.Activate(key); !res.Success {
			t.Fatalf("Activate: %+v", res)
		}
		for _, step := range []struct {
			wait  time.Duration
			state license.TermState
		}{
			{0, license.TermActive},
			{10 * 24 * time.Hour, license.TermEnding},
			{23 * 24 * time.Hour, license.TermLastDays},
			{8 * 24 * time.Hour, license.TermExpired},
		} {
			time.Sleep(step.wait)
			if got := mgr.Term().State; got != step.state {
				t.Errorf("state = %q, want %q", got, step.state)
			}
			if active := mgr.IsActivated(); active != (step.state != license.TermExpired) {
				t.Errorf("%s: IsActivated = %v", step.state, active)
			}
		}
	})
}

// TrialAvailable has to agree with what StartTrial then does.
func TestTrialAvailable(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		pub, priv := testKeyPair(t)
		mgr, err := license.NewManagerWithDir(license.NewVerifier(pub, testPolicy()), testPolicy(), t.TempDir(), testTrust(t))
		if err != nil {
			t.Fatal(err)
		}

		key := signToken(t, priv, "testprod", "9001", "SER1", 2, time.Now().Add(time.Hour).Unix())
		if res := mgr.Activate(key); !res.Success {
			t.Fatalf("Activate: %+v", res)
		}
		if mgr.TrialAvailable() {
			t.Error("offered over a license in force")
		}
		time.Sleep(2 * time.Hour)
		if mgr.TrialAvailable() || mgr.StartTrial().Success {
			t.Error("offered or started over an expired license")
		}

		if err := mgr.Deactivate(); err != nil {
			t.Fatal(err)
		}
		if !mgr.TrialAvailable() || !mgr.StartTrial().Success {
			t.Error("not offered or not started without a license")
		}
		if mgr.TrialAvailable() {
			t.Error("offered during a trial")
		}
		if got := mgr.Term().State; got != license.TermNone {
			t.Errorf("a trial has a term: %q", got)
		}
	})
}
