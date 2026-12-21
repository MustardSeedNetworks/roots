// SPDX-License-Identifier: BUSL-1.1

package license_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/license"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// testTrust trusts the account running the tests, which a state directory
// under t.TempDir() needs on Windows.
func testTrust(t *testing.T) securedir.Options {
	t.Helper()
	trust, err := license.CurrentUserTrust()
	if err != nil {
		t.Fatal(err)
	}
	return trust
}

func newTestManager(t *testing.T, dir string) *license.Manager {
	t.Helper()
	pub, _ := testKeyPair(t)
	mgr, err := license.NewManagerWithDir(license.NewVerifier(pub, testPolicy()), testPolicy(), dir, testTrust(t))
	if err != nil {
		t.Fatalf("NewManagerWithDir: %v", err)
	}
	return mgr
}

func TestSaveCreatesMissingDirPrivate(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "state", "testprod")

	if res := newTestManager(t, dir).StartTrial(); !res.Success {
		t.Fatalf("StartTrial: %+v", res)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o700 {
		t.Errorf("dir mode = %o, want 700", perm)
	}
	if status := newTestManager(t, dir).LoadStatus(); status != license.StatusLoaded {
		t.Errorf("reload status = %v, want %v", status, license.StatusLoaded)
	}
}

// A crash between writing the temporary file and renaming it leaves a stray
// temporary beside the state. The state already on disk must still load, and
// the next save must succeed.
func TestCrashBeforeRenameKeepsPreviousState(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if res := newTestManager(t, dir).StartTrial(); !res.Success {
		t.Fatalf("StartTrial: %+v", res)
	}
	stray := filepath.Join(dir, "."+testPolicy().LicenseFileName+".tmp-0123456789abcdef")
	if err := os.WriteFile(stray, []byte("half-writ"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := newTestManager(t, dir)
	if status := mgr.LoadStatus(); status != license.StatusLoaded {
		t.Fatalf("status = %v (%v), want %v", status, mgr.LoadError(), license.StatusLoaded)
	}
	if !mgr.IsTrialValid() {
		t.Error("previous trial state did not survive")
	}
	if res := mgr.StartTrial(); !res.Success {
		t.Errorf("save after crash: %+v", res)
	}
}
