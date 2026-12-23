// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package setupcode_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/setupcode"
)

// An installer resets the setup directory as root. What root left in the
// service's own tree goes, and nothing outside it.
func TestResetStaysWithTheServiceAccount(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	const service = 61001
	mkdir := func(t *testing.T, path string, uid int) string {
		t.Helper()
		if err := errors.Join(os.Mkdir(path, 0o700), os.Chown(path, uid, uid)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	link := func(t *testing.T, target, path string) {
		t.Helper()
		if err := errors.Join(os.Symlink(target, path), os.Lchown(path, service, service)); err != nil {
			t.Fatal(err)
		}
	}
	reset := func(home string) error {
		cli := setupcode.CLI{Program: "widget", Dir: func() (string, error) {
			return filepath.Join(home, "data", "setup"), nil
		}}
		return cli.Reset(t.Context(), io.Discard, nil)
	}
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }

	t.Run("what root left", func(t *testing.T) {
		home := mkdir(t, filepath.Join(t.TempDir(), "home"), service)
		setup := mkdir(t, filepath.Join(mkdir(t, filepath.Join(home, "data"), service), "setup"), 0)
		mkdir(t, filepath.Join(setup, "code"), 0)
		if err := reset(home); err != nil || exists(setup) {
			t.Errorf("Reset = %v, still there: %v", err, exists(setup))
		}
	})
	t.Run("a link for a directory on the way", func(t *testing.T) {
		base := t.TempDir()
		home := mkdir(t, filepath.Join(base, "home"), service)
		others := mkdir(t, filepath.Join(mkdir(t, filepath.Join(base, "others"), 0), "setup"), 0)
		link(t, filepath.Dir(others), filepath.Join(home, "data"))
		if err := reset(home); err == nil || !exists(others) {
			t.Errorf("Reset = %v, the other directory is there: %v", err, exists(others))
		}
	})
	t.Run("a link for the directory itself", func(t *testing.T) {
		base := t.TempDir()
		data := mkdir(t, filepath.Join(mkdir(t, filepath.Join(base, "home"), service), "data"), service)
		others := mkdir(t, filepath.Join(base, "others"), 0)
		mkdir(t, filepath.Join(others, "kept"), 0)
		link(t, others, filepath.Join(data, "setup"))
		if err := reset(filepath.Dir(data)); err != nil || exists(filepath.Join(data, "setup")) || !exists(filepath.Join(others, "kept")) {
			t.Errorf("Reset = %v, or the link stayed, or its target went", err)
		}
	})
}
