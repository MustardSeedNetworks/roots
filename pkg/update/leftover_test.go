// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// overLeftover is a host where an earlier run was cut off and left dir, which
// nobody can read, and the update verb there.
func overLeftover(t *testing.T, name string, files map[string]string) (f *fixture, c update.CLI, dir string) {
	t.Helper()
	f = newFixture(t, "0.28.0", "v0.29.0")
	dir = filepath.Join(filepath.Dir(f.dataDir), name)
	if err := update.MakePrivateDir(dir, f.updater.DataDirTrust); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "state", "widget.db"), "of the leftover")
	for file, body := range files {
		writeFile(t, filepath.Join(dir, file), body)
	}
	c = update.CLI{
		Product: f.updater.Product, Running: "0.28.0", DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
		Log: slog.New(slog.DiscardHandler), Out: io.Discard, SetupComplete: func() (bool, error) { return true, nil },
	}
	update.SetUpdater(&c, f.updater)
	if name == rollbackFolder { // the page offered it when it was asked for
		writeFile(t, filepath.Join(f.dataDir, update.RollbackName),
			`{"version":"0.27.0","replacedBy":"0.28.0","at":"2026-12-23T00:00:00Z"}`)
	}
	return f, c, dir
}

const rollbackFolder = ".widget-rollback"

// noWayBack is what an update says that is on and cannot be taken back.
const noWayBack = "going back to 0.28.0 is not possible: "

// cannotReadIn is what the status says before the folder of a leftover that is there.
const cannotReadIn = "What cannot be read is in "

// wantOffered checks whether Settings offers to go back, and that the reason says
// what to do if a leftover is in the way.
func wantOffered(t *testing.T, f *fixture, want bool) {
	t.Helper()
	if point, offered, err := update.LoadRollbackPoint(f.dataDir, f.read(t, "installed")); err != nil || offered != want {
		t.Errorf("going back is offered = %v (%+v, %v), want %v", offered, point, err, want)
	}
	st, _, err := update.LoadStatus(f.dataDir)
	says := strings.Contains(st.Error, "going back to the previous version is not possible") &&
		strings.Contains(st.Error, "move it elsewhere, or delete it")
	if err != nil || says == want {
		t.Errorf("status = %+v (%v); want the way out = %v", st, err, !want)
	}
}

// contents is every file below dir with what is in it.
// contents is what dir holds, without the two records an update keeps in the
// rollback directory on its own account.
func contents(t *testing.T, dir string) string {
	t.Helper()
	var all strings.Builder
	files := os.DirFS(dir)
	err := fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path == "undone.json" || path == "begun.json" {
			return err
		}
		body, err := fs.ReadFile(files, path)
		all.WriteString(path + ": " + string(body) + "\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all.String()
}

func wantNoted(t *testing.T, f *fixture, dir string, want update.Outcome) {
	t.Helper()
	st, _, err := update.LoadStatus(f.dataDir)
	_, folder, _ := strings.Cut(st.Error, cannotReadIn)
	folder, _, _ = strings.Cut(folder, "\n")
	if err != nil || st.Outcome != want || strings.Count(st.Error, cannotReadIn) != 1 || filepath.Base(folder) != filepath.Base(dir) {
		t.Errorf("status = %+v (%v); want %s that names %s once", st, err, want, dir)
	}
}

// A newer release installs over what an earlier run left and nobody can read, so
// that the leftover does not keep a security fix away. It neither uses nor deletes
// it, has its own way back, and goes on saying that it is there.
func TestUpdateOverADamagedLeftover(t *testing.T) {
	for name, tt := range map[string]struct {
		files  map[string]string
		staged int // folders with the name of an attempt once the update is on
	}{
		".widget-update-AAAAAAAAAAAAAAAAAAAAAAAAAA": {map[string]string{"attempt.json": "{"}, 1},
		rollbackFolder: {map[string]string{"point.json": "{", "asked.json": "{}"}, 0},
	} {
		t.Run("it installs, "+name, func(t *testing.T) {
			f, c, dir := overLeftover(t, name, tt.files)
			before := contents(t, dir)
			if err := c.RunPrivileged(t.Context(), update.Args{}); err != nil {
				t.Fatalf("Run = %v", err)
			}
			if f.read(t, "installed") != "v0.29.0" || f.read(t, "widget.db") != "results" {
				t.Errorf("%s runs on %q", f.read(t, "installed"), f.read(t, "widget.db"))
			}
			if after := contents(t, dir); after != before {
				t.Errorf("the leftover was\n%s\nand is\n%s", before, after)
			}
			wantNoted(t, f, dir, update.OutcomeInstalled)
			wantOffered(t, f, name != rollbackFolder)

			c.Running = "0.29.0"
			if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err == nil || !strings.Contains(err.Error(), dir) {
				t.Errorf("--settle = %v, want an error that names %s", err, dir)
			}
			// This update's own folder is the way back, or gone if there can be none.
			staged, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*"))
			if err != nil || len(staged) != tt.staged {
				t.Errorf("staging folders left: %v (%v)", staged, err)
			}
			wantNoted(t, f, dir, update.OutcomeInstalled)
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
				t.Errorf("--scheduled once it is gone = %v", err)
			}
			if st, _, err := update.LoadStatus(f.dataDir); err != nil || st.Outcome != update.OutcomeInstalled ||
				strings.Contains(st.Error, cannotReadIn) || strings.HasPrefix(st.Error, noWayBack) != (name == rollbackFolder) ||
				name != rollbackFolder && st.Error != "" {
				t.Errorf("once it is gone the status is %+v (%v)", st, err)
			}
		})
		t.Run("it goes back with its own copy, "+name, func(t *testing.T) {
			f, c, dir := overLeftover(t, name, tt.files)
			before := contents(t, dir)
			f.healthy = func(version string) bool { return version != "0.29.0" }
			if err := c.RunPrivileged(t.Context(), update.Args{}); !errors.Is(err, update.ErrRolledBack) {
				t.Fatalf("Run = %v, want ErrRolledBack", err)
			}
			if f.read(t, "installed") != "v0.28.0" || f.read(t, "widget.db") != "results" {
				t.Errorf("%s runs on %q", f.read(t, "installed"), f.read(t, "widget.db"))
			}
			if after := contents(t, dir); after != before {
				t.Errorf("the leftover was\n%s\nand is\n%s", before, after)
			}
			wantNoted(t, f, dir, update.OutcomeRolledBack)
			if name == rollbackFolder {
				wantOffered(t, f, false)
			}
		})
		t.Run("without a way back it changes nothing, "+name, func(t *testing.T) {
			f, c, dir := overLeftover(t, name, tt.files)
			before := contents(t, dir)
			f.updater.Verifier = fakeFetcher{refuse: map[string]bool{"v0.28.0": true}}
			if err := c.RunPrivileged(t.Context(), update.Args{}); err == nil {
				t.Fatal("Run = nil without the package of the running version")
			}
			if len(f.method.calls) != 0 || f.read(t, "widget.db") != "results" || contents(t, dir) != before {
				t.Errorf("calls = %v, data = %q, leftover:\n%s", f.method.calls, f.read(t, "widget.db"), contents(t, dir))
			}
			wantNoted(t, f, dir, update.OutcomeFailed)
		})
	}
}
