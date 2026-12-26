// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package msihelper

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

func trustedDir(t *testing.T) string {
	t.Helper()
	dir, err := securedir.Canonical(t.TempDir(), securedir.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
}

func chmod(path string, perm fs.FileMode) error { return os.Chmod(path, perm) }

// openToAll is a folder in which anyone may make something, and change only that.
func openToAll(t *testing.T, _ string) string {
	t.Helper()
	dir := trustedDir(t)
	if err := chmod(dir, 0o777|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	return dir
}

func letOthersChange(t *testing.T, dir string) {
	t.Helper()
	if err := chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
}

func TestAFolderThatOthersCanChangeIsRefused(t *testing.T) {
	parent, exe := programs(t)
	dir := Product{Name: "P", Version: "1"}.folder(parent)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	letOthersChange(t, dir)
	if err := place(dir, exe, &strings.Builder{}); err == nil {
		t.Error("place used the folder")
	}
	if _, err := os.Lstat(dir); err != nil {
		t.Errorf("the folder is gone: %v", err)
	}
}

// hold keeps path from being removed.
func hold(t *testing.T, path string) (letGo func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("nothing keeps root from removing a file")
	}
	dir := filepath.Dir(path)
	letGo = func() {
		if err := chmod(dir, 0o700); err != nil {
			t.Error(err)
		}
	}
	if err := chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = chmod(dir, 0o700) })
	return letGo
}
