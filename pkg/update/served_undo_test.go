// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// A release serves, saves something and is undone, and the undoing is cut off after each of
// its steps. What it saved is then in a copy, and the outcome says so. The host starts the
// release again after the cut.
func TestACutUndoingKnowsThatTheReleaseHadServed(t *testing.T) {
	const saved = "of the new release"
	for name, full := range map[string]bool{"room for a copy": false, "no room": true} {
		t.Run(name, func(t *testing.T) {
			for stop := 1; ; stop++ {
				f := marking(t)
				if full {
					f.noCopies()
				}
				serves, steps := false, 0
				f.healthy = func(version string) bool {
					if version == "0.29.0" && !serves {
						serves = true
						if err := f.answer(); err != nil {
							t.Fatal(err)
						}
						writeFile(t, filepath.Join(f.dataDir, "widget.db"), saved)
					}
					return version != "0.29.0"
				}
				f.updater.AfterStep = func() {
					if serves {
						steps++
					}
					if steps == stop {
						steps++
						panic(powerCut{})
					}
				}
				cut := cutOff(func() { _, _ = f.updater.Run(t.Context()) })
				if !cut {
					if stop < 3 {
						t.Fatalf("the undoing has only %d steps", stop)
					}
					return
				}
				f.updater.AfterStep = nil
				if f.updater.Running = afterCut(f, "0.28.0"); f.updater.Running == "0.29.0" {
					_ = f.answer() // it may not start yet
				}
				_, err := f.updater.Run(t.Context())
				if full && err != nil && strings.Contains(err.Error(), "no copy of it could be made") {
					update.SetFault(f.updater, nil) // there is room now
					_, err = f.updater.Run(t.Context())
				}
				if errors.Is(err, update.ErrHeld) {
					continue // the undoing had ended
				}
				want := "it had begun to serve: what was saved since the update began is in that copy"
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("step %d: Run = %v, want it to say %q", stop, err, want)
				}
				if !savedSomewhere(t, filepath.Dir(f.dataDir), saved) {
					t.Errorf("step %d: what the release had saved is gone: %v", stop, err)
				}
			}
		})
	}
}

// The run that installed the release does not give up either what that had saved once it had
// begun to serve. One that never answered has saved nothing for anybody, and goes.
func TestTheSameRunKeepsWhatWasSaved(t *testing.T) {
	const saved = "of the new release"
	var mark []byte
	start := func(t *testing.T, serves bool) (*fixture, error) {
		f := marking(t)
		f.noCopies()
		f.healthy = func(version string) bool { return version != "0.29.0" }
		first := true
		f.updater.Method = onStart{f.method, func() error {
			if !first {
				return nil
			}
			first = false
			mark, _ = os.ReadFile(filepath.Join(f.dataDir, unansweredFile)) // used below only if there is one
			writeFile(t, filepath.Join(f.dataDir, "widget.db"), saved)
			if serves {
				if err := f.answer(); err != nil {
					t.Error(err)
				}
			}
			update.SetFreeSpace(f.updater, 1<<20)
			return errors.New(strings.Repeat("what the service manager prints. ", 100))
		}}
		_, err := f.updater.Run(t.Context())
		return f, err
	}
	t.Run("it had not begun to serve", func(t *testing.T) {
		f, err := start(t, false)
		f.assertWentBack(t, err, true)
	})
	t.Run("it had begun to serve", func(t *testing.T) {
		f, err := start(t, true)
		f.assertWentBack(t, err, false)
		if err == nil || !strings.Contains(err.Error(), "The undoing waits for that room") || !strings.Contains(err.Error(), "MB there") {
			t.Errorf("Run = %v, want what it waits for", err)
		}
		if err = update.SaveStatus(f.dataDir, update.Status{Outcome: update.OutcomeFailed, Error: err.Error()}); err != nil {
			t.Fatal(err)
		}
		if st, _, loadErr := update.LoadStatus(f.dataDir); loadErr != nil || !strings.Contains(st.Error, "or wait for the next run") {
			t.Errorf("the status says %q, %v; want how to go on", st.Error, loadErr)
		}
		if f.down() {
			t.Error("the service is stopped")
		}
		if err = update.CheckState(f.updater.Product, f.dataDir); err != nil {
			t.Errorf("CheckState = %v", err)
		}
		if err = f.answer(); err != nil {
			t.Errorf("Answering = %v", err)
		}

		// A mark says nothing any more: a run that puts the package on again writes one.
		writeFile(t, filepath.Join(f.dataDir, unansweredFile), string(mark))
		f.updater.Running = afterCut(f, "0.28.0")
		_, err = f.updater.Run(t.Context())
		f.assertWentBack(t, err, false)

		update.SetFault(f.updater, nil) // there is room now
		_, err = f.updater.Run(t.Context())
		f.assertWentBack(t, err, true)
		if !strings.Contains(err.Error(), "it had begun to serve: what was saved since the update began is in that copy") {
			t.Errorf("Run = %v", err)
		}
		if !savedSomewhere(t, filepath.Dir(f.dataDir), saved) {
			t.Error("what the release had saved is gone")
		}
	})
}

// That the release had served could not be recorded at first, as on a full disk. It is once
// there is room for the copy.
func TestWhatCouldNotBeRecordedAtFirstIsLater(t *testing.T) {
	f := marking(t)
	var record string
	f.healthy = func(version string) bool {
		if version == "0.29.0" && record == "" {
			record = filepath.Join(f.workFolder(t), "served.json")
			if err := errors.Join(os.MkdirAll(filepath.Join(record, "in the way"), 0o700), f.answer()); err != nil {
				t.Error(err)
			}
		}
		return version != "0.29.0"
	}
	cutWhen(t, f, func() bool {
		if _, err := os.Stat(filepath.Join(filepath.Dir(record), "current")); record != "" && err == nil && !f.olderIsLive() {
			if info, statErr := os.Stat(record); statErr == nil && info.IsDir() {
				if err = os.RemoveAll(record); err != nil {
					t.Error(err)
				}
			}
		}
		return f.olderIsLive()
	})
	if info, err := os.Stat(record); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("%s: %v, want a record", record, err)
	}
	if err := f.again(t); err == nil || !strings.Contains(err.Error(), "it had begun to serve: what was saved since the update began is in that copy") {
		t.Errorf("Run = %v", err)
	}
}

func savedSomewhere(t *testing.T, dir, content string) bool {
	t.Helper()
	root := os.DirFS(dir)
	found := false
	err := fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Name() == "widget.db" {
			var raw []byte
			raw, err = fs.ReadFile(root, path)
			found = found || string(raw) == content
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}
