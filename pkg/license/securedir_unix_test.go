// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package license_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/MustardSeedNetworks/roots/pkg/license"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// A link planted at the state file must be neither read through nor written
// through: the load refuses it, and a save replaces the link itself.
func TestLinkAtStateFileIsNotFollowed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	const victimContent = "not license state"
	if err := os.WriteFile(victim, []byte(victimContent), 0o600); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, testPolicy().LicenseFileName)
	if err := os.Symlink(victim, statePath); err != nil {
		t.Fatal(err)
	}

	mgr := newTestManager(t, dir)
	if status := mgr.LoadStatus(); status != license.StatusUnreadable {
		t.Errorf("status = %v, want %v", status, license.StatusUnreadable)
	}
	if !errors.Is(mgr.LoadError(), securedir.ErrReparsePoint) {
		t.Errorf("LoadError = %v, want ErrReparsePoint", mgr.LoadError())
	}

	// An unusable load refuses a trial, so prove the write side on a manager
	// that loaded before the link was planted.
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	fresh := newTestManager(t, dir)
	if err := os.Symlink(victim, statePath); err != nil {
		t.Fatal(err)
	}
	if res := fresh.StartTrial(); !res.Success {
		t.Fatalf("StartTrial: %+v", res)
	}

	got, err := os.ReadFile(victim)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != victimContent {
		t.Errorf("link target was written through: %q", got)
	}
	info, err := os.Lstat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("state path mode = %v, want a regular file", info.Mode())
	}
}

// A directory someone else can write into is refused on both paths, and the
// save does not quietly re-permission it.
func TestSquattedDirIsRefused(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "testprod")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}

	mgr := newTestManager(t, dir)
	if res := mgr.StartTrial(); res.Success {
		t.Errorf("StartTrial into a world-writable dir succeeded: %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(dir, testPolicy().LicenseFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("state file was written: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o777 {
		t.Errorf("dir mode = %o, want it left at 777", perm)
	}

	if err := os.WriteFile(filepath.Join(dir, testPolicy().LicenseFileName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded := newTestManager(t, dir)
	if status := reloaded.LoadStatus(); status != license.StatusUnreadable {
		t.Errorf("status = %v, want %v", status, license.StatusUnreadable)
	}
	if !errors.Is(reloaded.LoadError(), securedir.ErrUnsafeAccess) {
		t.Errorf("LoadError = %v, want ErrUnsafeAccess", reloaded.LoadError())
	}
}

// An ancestor anyone can rename entries in makes the directory untrustworthy.
// That is a disk problem, not a construction error: the manager still comes
// back, reporting StatusUnreadable so the product falls to its free tier.
func TestUntrustedAncestorLoadsUnreadable(t *testing.T) {
	t.Parallel()
	open := filepath.Join(t.TempDir(), "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}

	mgr := newTestManager(t, filepath.Join(open, "state", "testprod"))
	if status := mgr.LoadStatus(); status != license.StatusUnreadable {
		t.Errorf("status = %v, want %v", status, license.StatusUnreadable)
	}
	if mgr.LoadError() == nil {
		t.Error("LoadError is nil")
	}
	if res := mgr.StartTrial(); res.Success {
		t.Errorf("StartTrial under an untrusted ancestor succeeded: %+v", res)
	}
}
