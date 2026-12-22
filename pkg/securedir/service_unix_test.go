// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package securedir_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

const serviceUID = 1234

// serviceDir is a directory of the service account's, seen by root.
func serviceDir(t *testing.T) *os.Root {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	dir := t.TempDir()
	if err := os.Chown(dir, serviceUID, serviceUID); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func uidOf(t *testing.T, root *os.Root, name string) uint32 {
	t.Helper()
	info, err := root.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("no owner reported")
	}
	return st.Uid
}

func TestHandToDirOwnerGivesRootsFileToTheService(t *testing.T) {
	root := serviceDir(t)
	if err := root.WriteFile("lock", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := securedir.HandToDirOwner(root, "lock"); err != nil {
		t.Fatal(err)
	}
	if uid := uidOf(t, root, "lock"); uid != serviceUID {
		t.Errorf("owner = %d, want %d", uid, serviceUID)
	}
}

// The service account can put anything in its directory, so root changes the
// owner of nothing but a plain file of its own with one name.
func TestHandToDirOwnerLeavesEverythingElse(t *testing.T) {
	root := serviceDir(t)
	outside := filepath.Join(t.TempDir(), "roots")
	if err := os.WriteFile(outside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("target", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(root.Name(), "linked")); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("target", "symlink"); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("other", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := root.Chown("other", 4321, 4321); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"linked", "symlink", "other"} {
		if err := securedir.HandToDirOwner(root, name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for name, want := range map[string]uint32{"linked": 0, "symlink": 0, "target": 0, "other": 4321} {
		if uid := uidOf(t, root, name); uid != want {
			t.Errorf("%s: owner = %d, want it left at %d", name, uid, want)
		}
	}
}
