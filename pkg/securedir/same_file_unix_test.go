// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package securedir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func linkDirectory(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestWhoMayNotLookWritesTheirOwn(t *testing.T) {
	t.Parallel()
	closed := filepath.Join(t.TempDir(), "closed")
	service := filepath.Join(closed, "service")
	if err := os.MkdirAll(service, 0o700); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(closed)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, before.Mode()) })
	if os.Geteuid() == 0 {
		t.Skip("root may look everywhere")
	}
	if _, err := SameFile(t.TempDir(), service); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("SameFile = %v, want no permission, or this proves nothing", err)
	}
	if MayBeSameFile(t.TempDir(), service) {
		t.Error("a user's own directory counts as the service's")
	}
}
