// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// untouchable is what must not change in dir and below while root works for the account
// that owns a link there. The change time shows a new owner or mode too, and one that is
// set to what it was. Nobody but root can even look until open is called.
func untouchable(t *testing.T, dir string) (open func(), changed func() string) {
	t.Helper()
	look := func() string {
		var all strings.Builder
		if err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
			if err != nil || path == dir { // its own mode is changed here
				return err
			}
			var st unix.Stat_t
			if err = unix.Lstat(path, &st); err != nil {
				return err
			}
			fmt.Fprintf(&all, "%s mode %o owner %d:%d changed %v\n", path, st.Mode, st.Uid, st.Gid, st.Ctim)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return all.String()
	}
	before := look()
	mode := func(perm fs.FileMode) {
		if err := os.Chmod(dir, perm); err != nil {
			t.Fatal(err)
		}
	}
	mode(0)
	open = func() { mode(0o700) }
	t.Cleanup(open)
	return open, func() string {
		if after := look(); after != before {
			return "before\n" + before + "after\n" + after
		}
		return ""
	}
}

// The data directory belongs to the service's account and the updater is root, so
// nothing may go through a link there: not the copy, an update, a rollback or the
// undoing of an update that failed.
func TestNothingGoesThroughALinkOfAKeptEntry(t *testing.T) {
	ways := map[string]func(*update.Updater){
		"swapped": func(*update.Updater) {}, "one by one": update.SetOneByOne, "no exchange": update.SetNoExchange,
	}
	for name, way := range ways {
		for _, fails := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, the update fails %v", name, fails), func(t *testing.T) {
				f := beforeUpdate(t)
				way(f.updater)
				f.healthy = func(version string) bool { return !fails || version != "0.29.0" }
				elsewhere := t.TempDir()
				for _, kept := range []string{"lists", "notes.txt"} {
					in, out := filepath.Join(f.dataDir, kept), filepath.Join(elsewhere, kept)
					if err := errors.Join(os.Rename(in, out), os.Symlink(out, in)); err != nil {
						t.Fatal(err)
					}
				}
				open, changed := untouchable(t, elsewhere)
				if _, err := f.updater.Run(t.Context()); fails != errors.Is(err, update.ErrRolledBack) || !fails && err != nil {
					t.Fatalf("the update = %v", err)
				}
				if !fails {
					f.updater.Running = "0.29.0"
					requestRollback(t, f.dataDir)
					if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
						t.Fatalf("the rollback = %q, %v", got, err)
					}
				}
				open()
				if got := changed(); got != "" {
					t.Errorf("what the links lead to was changed:\n%s", got)
				}
				for _, kept := range []string{"lists", "notes.txt"} {
					if to, err := os.Readlink(filepath.Join(f.dataDir, kept)); err != nil || to != filepath.Join(elsewhere, kept) {
						t.Errorf("%s leads to %q (%v)", kept, to, err)
					}
				}
			})
		}
	}
}
