// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// The service account owns the data directory's parent, so it can replace
// the directory with a link. Every entry point refuses a linked data
// directory rather than following it.
func TestALinkedDataDirectoryIsRefused(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 { // root's own is followed
		if err := os.Lchown(link, 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := update.SaveRequest(real, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "admin"}); err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"OpenDataDir": func() error {
			root, err := update.OpenDataDir(link)
			if err != nil {
				return err
			}
			return errors.Join(errors.New("opened"), root.Close())
		},
		"Due":          func() error { _, _, _, err := update.Due(link, claimed); return err },
		"TakeRequest":  func() error { _, _, err := update.TakeRequest(link); return err },
		"SaveSettings": func() error { return update.SaveSettings(link, update.Settings{Mode: update.ModeCheck}) },
		"RunGuard":     func() error { _, err := update.NewRunGuard(link).Acquire(); return err },
		"CopyState":    func() error { return update.CopyState(link, filepath.Join(t.TempDir(), "copy")) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s followed a linked data directory", name)
		}
	}
	for _, path := range spellings(t, link) {
		if folder, err := update.RealDataDir(path); err == nil {
			t.Errorf("RealDataDir(%s) = %s; want it refused", path, folder)
		}
		if root, err := update.OpenDataDir(path); err == nil {
			t.Errorf("OpenDataDir followed %s", path)
			_ = root.Close()
		}
	}
	if _, pending, err := update.PendingRequest(real); err != nil || !pending {
		t.Fatalf("the request behind the link: pending %v, %v; want it untouched", pending, err)
	}
}

// A run lock the service account replaced with a link out of the data
// directory is not opened.
func TestRunGuardRefusesALinkOutOfTheDataDirectory(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(outside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, update.RunLockName)); err != nil {
		t.Fatal(err)
	}
	if _, err := update.NewRunGuard(dir).Acquire(); err == nil || errors.Is(err, update.ErrRunLockHeld) {
		t.Fatalf("Acquire through a link out of the data directory = %v; want it refused", err)
	}
}
