// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// Windows moves the entries of the data one by one, and something that has one of them
// open can stop that halfway. No release may start on the mix then, the newer data are
// whole beside it, and the next run puts the older ones back whole.
func TestAMoveThatFailsHalfwayIsFinishedByTheNextRun(t *testing.T) {
	older := map[string]string{"app.db": "older app", "lists.json": "older lists", "widget.db": "results"}
	for name, lets := range map[string]bool{"open for a moment": true, "open for good": false} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			for entry, content := range older {
				writeFile(t, filepath.Join(f.dataDir, entry), content)
			}
			f.healthy = func(version string) bool {
				if version == "0.29.0" {
					for entry := range older {
						writeFile(t, filepath.Join(f.dataDir, entry), "newer "+entry)
					}
				}
				return version != "0.29.0"
			}
			closed, opened := make(chan error, 1), false
			var file windows.Handle
			f.updater.AfterStep = func() {
				_, mixed := os.Lstat(filepath.Join(f.dataDir, update.MixedName))
				if _, moved := os.Lstat(filepath.Join(f.dataDir, "app.db")); opened || mixed != nil || moved == nil {
					return
				}
				opened = true
				file = openAsAScannerDoes(t, filepath.Join(f.dataDir, "lists.json"))
				if lets {
					time.AfterFunc(300*time.Millisecond, func() { closed <- windows.CloseHandle(file) })
				}
			}
			_, err := f.updater.Run(t.Context())
			if !opened {
				t.Fatalf("Run = %v, and no entry was moved", err)
			}
			if !lets {
				if err == nil || errors.Is(err, update.ErrRolledBack) {
					t.Errorf("Run = %v, want the undoing not finished", err)
				}
				if err = update.CheckState(f.updater.Product, f.dataDir); !errors.Is(err, update.ErrStateMixed) {
					t.Errorf("CheckState = %v on data of two versions", err)
				}
				closed <- windows.CloseHandle(file)
				f.updater.Running = afterCut(f, "0.28.0")
				_, err = f.updater.Run(t.Context())
			}
			if closeErr := <-closed; closeErr != nil {
				t.Fatal(closeErr)
			}
			if !errors.Is(err, update.ErrRolledBack) {
				t.Errorf("Run = %v, want the update undone", err)
			}
			if err = update.CheckState(f.updater.Product, f.dataDir); err != nil {
				t.Errorf("CheckState = %v after that", err)
			}
			kept := contentsBeside(t, f)
			for entry, want := range older {
				if got := f.read(t, entry); got != want {
					t.Errorf("%s = %q, want %q", entry, got, want)
				}
				if !kept["newer "+entry] {
					t.Errorf("what the new release wrote to %s is gone", entry)
				}
			}
		})
	}
}

// contentsBeside has the content of every small file beside the data.
func contentsBeside(t *testing.T, f *fixture) map[string]bool {
	t.Helper()
	found, beside := map[string]bool{}, os.DirFS(filepath.Dir(f.dataDir))
	err := fs.WalkDir(beside, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path == filepath.Base(f.dataDir) {
				return fs.SkipDir
			}
			return nil
		}
		if info, infoErr := entry.Info(); infoErr != nil || info.Size() > 1<<10 {
			return infoErr
		}
		raw, err := fs.ReadFile(beside, path)
		found[string(raw)] = true
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}
