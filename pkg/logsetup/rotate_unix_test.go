// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package logsetup_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/logsetup"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestRotatingFileIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "logs", "daemon.log")
	w, err := logsetup.RotatingFile(path, logsetup.Rotation{MaxSizeMB: 1, MaxBackups: 2})
	if err != nil {
		t.Fatalf("RotatingFile: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })

	if got := mode(t, filepath.Dir(path)); got != 0o700 {
		t.Errorf("created directory mode = %o; want 700", got)
	}
	if got := mode(t, path); got != 0o600 {
		t.Errorf("file mode before the first write = %o; want 600", got)
	}
	if _, err = w.Write([]byte("line\n")); err != nil {
		t.Fatal(err)
	}
	if err = w.Rotate(); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), "daemon-*.log"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("rotated files = %v, %v; want one", matches, err)
	}
	for _, p := range []string{path, matches[0]} {
		if got := mode(t, p); got != 0o600 {
			t.Errorf("%s mode after rotation = %o; want 600", filepath.Base(p), got)
		}
	}
}

func TestRotatingFileLeavesAnExistingDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	before := mode(t, dir)
	w, err := logsetup.RotatingFile(filepath.Join(dir, "daemon.log"), logsetup.Rotation{MaxSizeMB: 1})
	if err != nil {
		t.Fatalf("RotatingFile: %v", err)
	}
	_ = w.Close()
	if got := mode(t, dir); got != before {
		t.Errorf("existing directory mode = %o; want it left at %o", got, before)
	}
	if got := mode(t, filepath.Join(dir, "daemon.log")); got != 0o600 {
		t.Errorf("file mode = %o; want 600", got)
	}
}

func TestRotatingFileWithTrustRefusesALink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "daemon.log")
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	_, err := logsetup.RotatingFile(path, logsetup.Rotation{MaxSizeMB: 1, Trust: &securedir.Options{}})
	if !errors.Is(err, securedir.ErrReparsePoint) {
		t.Fatalf("RotatingFile over a link = %v; want ErrReparsePoint", err)
	}
}

func TestRotatingFileWithTrustNeedsTheDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "daemon.log")
	if _, err := logsetup.RotatingFile(path, logsetup.Rotation{Trust: &securedir.Options{}}); err == nil {
		t.Fatal("RotatingFile created a directory the installer should have secured")
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("directory exists after a refused open: %v", err)
	}
}
