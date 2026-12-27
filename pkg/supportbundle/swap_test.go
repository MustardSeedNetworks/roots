// SPDX-License-Identifier: BUSL-1.1

package supportbundle_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/supportbundle"
)

func TestSwapAcrossSeveralDirectories(t *testing.T) {
	config, data := t.TempDir(), t.TempDir()
	writeTree(t, config, map[string]string{"app.json": "old config"})
	writeTree(t, data, map[string]string{"app.db": "old db", "app.db-wal": "old wal"})
	configRoot, dataRoot := openRoot(t, config), openRoot(t, data)

	swap := newSwap(t, config)
	defer swap.Abort()
	steps := []error{
		swap.Write(configRoot, "app.json", strings.NewReader("new config"), 0o600),
		swap.Write(dataRoot, "app.db", strings.NewReader("new db"), 0o600),
		swap.Write(dataRoot, "certs/server.crt", strings.NewReader("cert"), 0o644),
		swap.Remove(dataRoot, "app.db-wal"),
	}
	if err := errors.Join(steps...); err != nil {
		t.Fatal(err)
	}
	if got := readTree(t, data)["app.db"]; got != "old db" {
		t.Fatalf("app.db = %q before Commit: staging changed a live file", got)
	}
	if err := swap.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := readTree(t, config); !maps.Equal(got, map[string]string{"app.json": "new config"}) {
		t.Errorf("config dir = %v", got)
	}
	if got := readTree(t, data); !maps.Equal(got, map[string]string{"app.db": "new db", "certs/server.crt": "cert"}) {
		t.Errorf("data dir = %v", got)
	}
	if runtime.GOOS != "windows" {
		for name, want := range map[string]os.FileMode{"app.db": 0o600, "certs/server.crt": 0o644, "certs": os.ModeDir | 0o700} {
			if info, err := os.Stat(filepath.Join(data, name)); err != nil || info.Mode() != want {
				t.Errorf("%s mode = %v (%v), want %v", name, info.Mode(), err, want)
			}
		}
	}
}

func TestSwapAbortLeavesEverythingAsItWas(t *testing.T) {
	dir := t.TempDir()
	before := map[string]string{"keep.json": "precious", "gone.json": "also precious"}
	writeTree(t, dir, before)
	root := openRoot(t, dir)

	swap := newSwap(t, dir)
	steps := []error{
		swap.Write(root, "keep.json", strings.NewReader("new"), 0o600),
		swap.Write(root, "fresh/deep/file", strings.NewReader("new"), 0o600),
		swap.Remove(root, "gone.json"),
	}
	if err := errors.Join(steps...); err != nil {
		t.Fatal(err)
	}
	swap.Abort()
	swap.Abort()
	if got := readTree(t, dir); !maps.Equal(got, before) {
		t.Errorf("after Abort = %v, want %v", got, before)
	}
	if _, err := os.Lstat(filepath.Join(dir, "fresh")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Abort left the directory it created: %v", err)
	}
	if err := swap.Commit(); err == nil {
		t.Error("Commit after Abort succeeded")
	}
	if err := swap.Write(root, "late", strings.NewReader(""), 0o600); err == nil {
		t.Error("Write after Abort succeeded")
	}
}

func TestSwapRefusesMisuse(t *testing.T) {
	root := openRoot(t, t.TempDir())
	swap := newSwap(t, root.Name())
	defer swap.Abort()
	if err := swap.Write(root, "a", strings.NewReader(""), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root.Name())
	if err != nil || len(entries) != 1 {
		t.Fatalf("staging directory holds %v (%v), want the one staged file", entries, err)
	}
	for label, err := range map[string]error{
		"its own staged file": swap.Remove(root, entries[0].Name()),
		"second write":        swap.Write(root, "a", strings.NewReader(""), 0o600),
		"same file by case":   swap.Remove(root, "A"),
		"setuid mode":         swap.Write(root, "b", strings.NewReader(""), 0o4755),
		"directory mode":      swap.Write(root, "c", strings.NewReader(""), os.ModeDir|0o700),
		"unsafe name":         swap.Write(root, "../d", strings.NewReader(""), 0o600),
		"unsafe removal":      swap.Remove(root, "/etc/passwd"),
	} {
		if err == nil {
			t.Errorf("%s was accepted", label)
		}
	}
}

func TestSwapRefusesUnsafeDestinations(t *testing.T) {
	tests := []struct {
		name  string
		links bool
		setup func(t *testing.T, dir, outside string)
		file  string
	}{
		{"destination is a directory", false, func(t *testing.T, dir, _ string) {
			if err := os.Mkdir(filepath.Join(dir, "settings.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "settings.json"},
		{"parent is a file", false, func(t *testing.T, dir, _ string) {
			writeTree(t, dir, map[string]string{"certs": "not a directory"})
		}, "certs/server.key"},
		{"destination is a link", true, func(t *testing.T, dir, outside string) {
			if err := os.Symlink(filepath.Join(outside, "target"), filepath.Join(dir, "settings.json")); err != nil {
				t.Fatal(err)
			}
		}, "settings.json"},
		{"parent is a link out", true, func(t *testing.T, dir, outside string) {
			if err := os.Symlink(outside, filepath.Join(dir, "certs")); err != nil {
				t.Fatal(err)
			}
		}, "certs/server.key"},
		{"parent is a link inside", true, func(t *testing.T, dir, _ string) {
			writeTree(t, dir, map[string]string{"real/server.key": "real"})
			if err := os.Symlink("real", filepath.Join(dir, "certs")); err != nil {
				t.Fatal(err)
			}
		}, "certs/server.key"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.links {
				skipWithoutSymlinks(t)
			}
			dir, outside := t.TempDir(), t.TempDir()
			writeTree(t, outside, map[string]string{"target": "outside"})
			tc.setup(t, dir, outside)
			root := openRoot(t, dir)
			before := readTree(t, dir)

			swap := newSwap(t, dir)
			defer swap.Abort()
			if err := swap.Write(root, tc.file, strings.NewReader("new"), 0o600); !errors.Is(err, supportbundle.ErrUnsafeTarget) {
				t.Errorf("Write = %v, want ErrUnsafeTarget", err)
			}
			if err := swap.Remove(root, tc.file); !errors.Is(err, supportbundle.ErrUnsafeTarget) {
				t.Errorf("Remove = %v, want ErrUnsafeTarget", err)
			}
			swap.Abort()
			if got := readTree(t, dir); !maps.Equal(got, before) {
				t.Errorf("a refused swap changed the directory: %v", got)
			}
			if got := readTree(t, outside); !maps.Equal(got, map[string]string{"target": "outside"}) {
				t.Errorf("a refused swap wrote outside the directory: %v", got)
			}
		})
	}
}

// A link planted after staging and before Commit is caught before the first
// rename, so nothing changes.
func TestSwapCommitRechecksDestinations(t *testing.T) {
	skipWithoutSymlinks(t)
	dir, outside := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{"a.json": "precious a", "certs/b.key": "precious b"})
	root := openRoot(t, dir)

	swap := newSwap(t, dir)
	defer swap.Abort()
	if err := errors.Join(
		swap.Write(root, "a.json", strings.NewReader("new a"), 0o600),
		swap.Write(root, "certs/b.key", strings.NewReader("new b"), 0o600),
	); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "certs"), filepath.Join(outside, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "moved"), filepath.Join(dir, "certs")); err != nil {
		t.Fatal(err)
	}
	if err := swap.Commit(); !errors.Is(err, supportbundle.ErrUnsafeTarget) {
		t.Fatalf("Commit = %v, want ErrUnsafeTarget", err)
	}
	if got := readTree(t, dir); !maps.Equal(got, map[string]string{"a.json": "precious a"}) {
		t.Errorf("directory after a refused commit = %v", got)
	}
}

// A rename that fails partway through Commit puts back every original the
// commit had already replaced or removed.
func TestSwapCommitFailureRestoresTheOriginals(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test user cannot write to")
	}
	for _, lockedExists := range []bool{true, false} {
		name := "locked file exists"
		if !lockedExists {
			name = "locked file is new"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			before := map[string]string{"a.json": "precious a", "gone.json": "precious gone"}
			if lockedExists {
				before["z/locked.json"] = "precious locked"
			} else if err := os.Mkdir(filepath.Join(dir, "z"), 0o700); err != nil {
				t.Fatal(err)
			}
			writeTree(t, dir, before)
			root := openRoot(t, dir)

			swap := newSwap(t, dir)
			defer swap.Abort()
			if err := errors.Join(
				swap.Write(root, "a.json", strings.NewReader("new a"), 0o600),
				swap.Remove(root, "gone.json"),
				swap.Write(root, "z/locked.json", strings.NewReader("new locked"), 0o600),
			); err != nil {
				t.Fatal(err)
			}
			if err := root.Chmod("z", 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = root.Chmod("z", 0o700) })

			if err := swap.Commit(); err == nil {
				t.Fatal("Commit succeeded into a directory it cannot write")
			}
			if err := root.Chmod("z", 0o700); err != nil {
				t.Fatal(err)
			}
			// The staged file in the locked directory could not be removed. The
			// next start does that.
			if err := supportbundle.Recover(dir); err != nil {
				t.Fatal(err)
			}
			got := readTree(t, dir)
			if !maps.Equal(got, before) {
				t.Errorf("after a failed commit = %v, want %v", got, before)
			}
		})
	}
}

func TestSwapRefusesFilesOwnedByAnotherUser(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		t.Skip("changing a file's owner needs root")
	}
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"settings.json": "someone else's"})
	if err := os.Chown(filepath.Join(dir, "settings.json"), 12345, 12345); err != nil {
		t.Fatal(err)
	}
	swap := newSwap(t, dir)
	defer swap.Abort()
	err := swap.Write(openRoot(t, dir), "settings.json", strings.NewReader("new"), 0o600)
	if !errors.Is(err, supportbundle.ErrUnsafeTarget) || !strings.Contains(err.Error(), "uid 12345") {
		t.Fatalf("Write = %v, want an ownership refusal naming uid 12345", err)
	}
}

// Run as root into a directory a service account owns, the restored files
// and the directories made for them take that account as owner.
func TestSwapGivesFilesTheirDirectorysOwner(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		t.Skip("changing a file's owner needs root")
	}
	dir := t.TempDir()
	if err := os.Chown(dir, 12345, 12345); err != nil {
		t.Fatal(err)
	}
	swap := newSwap(t, dir)
	defer swap.Abort()
	if err := swap.Write(openRoot(t, dir), "auth/key", strings.NewReader("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := swap.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"auth", "auth/key"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if uid := ownerUID(info); uid != 12345 {
			t.Errorf("%s is owned by uid %d, want 12345", name, uid)
		}
	}
}

const random26 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

func TestSideFile(t *testing.T) {
	for name, want := range map[string]bool{
		".settings.json.restore-" + random26:                     true,
		"certs/.server.key.pre-restore-" + random26:              true,
		".a.restore-" + strings.Repeat("2", 26):                  true,
		"library/.restore-install":                               true,
		".restore-undo":                                          true,
		".restore-clean":                                         true,
		"settings.json":                                          false,
		".settings.json":                                         false,
		".settings.json.restore-" + "abcdefghijklmnopqrstuvwxyz": false,
		".settings.json.restore-" + random26[:25]:                false,
		".settings.json.backup-" + random26:                      false,
		"..restore-" + random26:                                  false,
		".settings.json.restore" + random26:                      false,
	} {
		if got := supportbundle.SideFile(name); got != want {
			t.Errorf("SideFile(%q) = %v, want %v", name, got, want)
		}
	}
}

// A restore that crashed leaves side files. The next one clears what is safe
// to clear and refuses to lose an original that may be the only copy.
func TestSwapClearsWhatACrashedRestoreLeft(t *testing.T) {
	staged := ".settings.json.restore-" + random26
	aside := ".settings.json.pre-restore-" + random26
	other := ".other.json.pre-restore-" + random26

	t.Run("destination present", func(t *testing.T) {
		dir := t.TempDir()
		writeTree(t, dir, map[string]string{
			"settings.json": "live", staged: "half written", aside: "superseded", other: "not ours",
		})
		root := openRoot(t, dir)
		swap := newSwap(t, dir)
		defer swap.Abort()
		if err := swap.Write(root, "settings.json", strings.NewReader("restored"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := swap.Commit(); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"settings.json": "restored", other: "not ours"}
		if got := readTree(t, dir); !maps.Equal(got, want) {
			t.Errorf("after restore = %v, want %v", got, want)
		}
	})

	t.Run("destination missing", func(t *testing.T) {
		dir := t.TempDir()
		writeTree(t, dir, map[string]string{aside: "the only copy"})
		root := openRoot(t, dir)
		swap := newSwap(t, dir)
		defer swap.Abort()
		err := swap.Write(root, "settings.json", strings.NewReader("restored"), 0o600)
		if !errors.Is(err, supportbundle.ErrUnsafeTarget) || !strings.Contains(err.Error(), aside) {
			t.Fatalf("Write = %v, want a refusal naming %s", err, aside)
		}
		swap.Abort()
		if got := readTree(t, dir); !maps.Equal(got, map[string]string{aside: "the only copy"}) {
			t.Errorf("after the refusal = %v", got)
		}
	})
}

func TestSwapRefusesADirectoryOwnedByAnotherUser(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		t.Skip("changing a file's owner needs root")
	}
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"certs/server.crt": "cert"})
	if err := os.Chown(filepath.Join(dir, "certs"), 12345, 12345); err != nil {
		t.Fatal(err)
	}
	swap := newSwap(t, dir)
	defer swap.Abort()
	err := swap.Write(openRoot(t, dir), "certs/server.key", strings.NewReader("key"), 0o600)
	if !errors.Is(err, supportbundle.ErrUnsafeTarget) || !strings.Contains(err.Error(), "uid 12345") {
		t.Fatalf("Write = %v, want an ownership refusal naming uid 12345", err)
	}
	swap.Abort()
	if _, statErr := os.Lstat(filepath.Join(dir, "certs", "server.key")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("a refused write left server.key: %v", statErr)
	}
	if got := readTree(t, dir); !maps.Equal(got, map[string]string{"certs/server.crt": "cert"}) {
		t.Errorf("a refused write left %v", got)
	}
}
