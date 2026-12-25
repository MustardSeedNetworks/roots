// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The restore of a product whose configuration and database lie in two
// directories. A database's old log is not in the backup and has to go.
var (
	filesBefore = map[string]string{
		"config/app.json": "old", "config/keyring": "old", "data/app.db": "old", "data/app.db-wal": "old",
	}
	filesAfter = map[string]string{
		"config/app.json": "new", "config/keyring": "new", "data/app.db": "new", "data/certs/server.crt": "new",
	}
)

const (
	killedExit  = 9
	envKillDir  = "SUPPORTBUNDLE_KILL_DIR"
	envKillAt   = "SUPPORTBUNDLE_KILL_AT"
	envFailAt   = "SUPPORTBUNDLE_FAIL_AT"
	envRecovery = "SUPPORTBUNDLE_RECOVER"
)

// TestKillChild is the process that TestKillAtEveryStep ends.
func TestKillChild(t *testing.T) {
	dir := os.Getenv(envKillDir)
	if dir == "" {
		t.Skip("a helper of TestKillAtEveryStep")
	}
	killAt, _ := strconv.Atoi(os.Getenv(envKillAt))
	failAt, _ := strconv.Atoi(os.Getenv(envFailAt))
	steps := 0
	step = func() error {
		steps++
		if steps == killAt {
			os.Exit(killedExit)
		}
		if steps == failAt {
			return errors.New("this step fails")
		}
		return nil
	}
	if os.Getenv(envRecovery) != "" {
		if err := Recover(filepath.Join(dir, "config")); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := restoreAll(t, dir); (err != nil) != (failAt != 0) {
		t.Fatalf("Commit = %v, with step %d made to fail", err, failAt)
	}
}

func restoreAll(t *testing.T, dir string) error {
	t.Helper()
	roots := map[string]*os.Root{}
	for _, name := range []string{"config", "data"} {
		root, err := os.OpenRoot(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = root.Close() }()
		roots[name] = root
	}
	swap, err := NewSwap(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	defer swap.Abort()
	for _, name := range slices.Sorted(maps.Keys(filesAfter)) {
		where, file, _ := strings.Cut(name, "/")
		if err = swap.Write(roots[where], file, strings.NewReader(filesAfter[name]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err = swap.RemoveDatabaseLogs(roots["data"], "app.db"); err != nil {
		t.Fatal(err)
	}
	return swap.Commit()
}

// runKilled runs TestKillChild and reports whether it was ended at killAt.
func runKilled(t *testing.T, dir string, killAt int, env ...string) bool {
	t.Helper()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestKillChild$")
	child.Env = append(os.Environ(), append(env, envKillDir+"="+dir, envKillAt+"="+strconv.Itoa(killAt))...)
	out, err := child.CombinedOutput()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == killedExit {
		return true
	}
	if err != nil {
		t.Fatalf("the restore failed: %v\n%s", err, out)
	}
	return false
}

func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	tree := os.DirFS(dir)
	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(tree, name)
		files[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func newInstall(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range filesBefore {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(content), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A process is ended after every change a restore makes, whether the restore
// goes through or fails and is undone. What ends it next is itself ended after
// every change it makes, and then runs once more. The files are then all old or
// all new, with nothing beside them. This shows what a killed process leaves, not
// what a disk loses that had not written its cache.
func TestKillAtEveryStep(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		failAt int
	}{{"goes through", 0}, {"fails halfway", 5}, {"fails at its last rename", 9}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fail := envFailAt + "=" + strconv.Itoa(tt.failAt)
			outcomes := map[string]bool{}
			for first := 1; ; first++ {
				dir := newInstall(t)
				if !runKilled(t, dir, first, fail) {
					break
				}
				for second := 1; ; second++ {
					again := t.TempDir()
					if err := os.CopyFS(again, os.DirFS(dir)); err != nil {
						t.Fatal(err)
					}
					moveRecorded(t, dir, again)
					killed := runKilled(t, again, second, envRecovery+"=1")
					if err := Recover(filepath.Join(again, "config")); err != nil {
						t.Fatalf("cut at %d and %d: %v", first, second, err)
					}
					got := filesUnder(t, again)
					switch {
					case maps.Equal(got, filesBefore):
						outcomes["old"] = true
					case maps.Equal(got, filesAfter):
						outcomes["new"] = true
					default:
						t.Errorf("cut at %d and %d: %v", first, second, got)
					}
					if !killed {
						break
					}
				}
			}
			want := map[string]bool{"new": true}
			if tt.failAt != 0 {
				want["old"] = true
			}
			if !maps.Equal(outcomes, want) {
				t.Errorf("the restores ended with %v, want %v", outcomes, want)
			}
		})
	}
}

// moveRecorded makes a copied install's record name the copy.
func moveRecorded(t *testing.T, from, to string) {
	t.Helper()
	from, err := filepath.EvalSymlinks(from)
	if err != nil {
		t.Fatal(err)
	}
	to, err = filepath.EvalSymlinks(to)
	if err != nil {
		t.Fatal(err)
	}
	config, err := os.OpenRoot(filepath.Join(to, "config"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = config.Close() }()
	quote := func(s string) string { return strings.Trim(fmt.Sprintf("%q", s), `"`) }
	for _, name := range recordNames {
		data, readErr := config.ReadFile(name)
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}
		moved := strings.ReplaceAll(string(data), quote(from), quote(to))
		if err = errors.Join(readErr, config.WriteFile(name, []byte(moved), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
}

// recordOf leaves the record of a restore into dir that was cut off before its
// first rename.
func recordOf(t *testing.T, dir string, doc record) {
	t.Helper()
	data, err := json.Marshal(doc)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, recordInstall), data, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

const random26 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// A record that cannot be followed stops the start, and nothing is changed.
func TestRecoverRefusesARecordItCannotTrust(t *testing.T) {
	staged, aside := ".a.restore-"+random26, ".a.pre-restore-"+random26
	good := recordFile{Name: "a", Staged: staged, Aside: aside, Existed: true}
	for name, tt := range map[string]struct {
		doc  func(t *testing.T, elsewhere string) record
		want string
	}{
		"another file's side file": {func(*testing.T, string) record {
			return record{Dirs: []string{"."}, Files: []recordFile{{Name: "a", Staged: ".b.restore-" + random26, Aside: aside, Existed: true}}}
		}, "not a side file"},
		"no side file": {func(*testing.T, string) record {
			return record{Dirs: []string{"."}, Files: []recordFile{{Name: "a", Staged: "b", Aside: aside, Existed: true}}}
		}, "not a side file"},
		"a name that climbs": {func(*testing.T, string) record {
			return record{Dirs: []string{"."}, Files: []recordFile{{Name: "../a", Staged: staged}}}
		}, "clean relative path"},
		"a relative directory": {func(*testing.T, string) record {
			return record{Dirs: []string{".", "elsewhere"}, Files: []recordFile{good}}
		}, "not a full path"},
		"a directory behind a link": {func(t *testing.T, elsewhere string) record {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(elsewhere, link); err != nil {
				t.Skip("no symbolic links here")
			}
			return record{Dirs: []string{".", link}, Files: []recordFile{good}}
		}, "link in the path"},
		"a directory that is gone": {func(_ *testing.T, elsewhere string) record {
			return record{Dirs: []string{".", filepath.Join(elsewhere, "gone")}, Files: []recordFile{good}}
		}, "gone"},
		"a directory it does not list": {func(*testing.T, string) record {
			return record{Dirs: []string{"."}, Files: []recordFile{{Dir: 1, Name: "a", Staged: staged}}}
		}, "does not list"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			elsewhere, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for file, content := range map[string]string{"a": "old", staged: "new"} {
				if err = os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			recordOf(t, dir, tt.doc(t, elsewhere))
			before := filesUnder(t, dir)
			err = Recover(dir)
			if !errors.Is(err, ErrUnfinished) || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), dir) {
				t.Errorf("Recover = %v, want a refusal with %q that names the folder", err, tt.want)
			}
			if got := filesUnder(t, dir); !maps.Equal(got, before) {
				t.Errorf("the refusal changed the files to %v", got)
			}
		})
	}
}

func TestRecoverRefusesADamagedRecord(t *testing.T) {
	dir := t.TempDir()
	if err := Unfinished(dir); err != nil {
		t.Fatalf("Unfinished = %v without a restore", err)
	}
	if err := os.WriteFile(filepath.Join(dir, recordInstall), []byte(`{"dirs":[`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Recover(dir); !errors.Is(err, ErrUnfinished) {
		t.Errorf("Recover = %v, want ErrUnfinished", err)
	}
	if err := Unfinished(dir); !errors.Is(err, ErrUnfinished) {
		t.Errorf("Unfinished = %v, want ErrUnfinished", err)
	}
	if _, err := NewSwap(dir); !errors.Is(err, ErrUnfinished) {
		t.Errorf("NewSwap = %v, want ErrUnfinished", err)
	}
}

// Finishing fails, says so, and goes through at the next start.
func TestRecoverTriesAgain(t *testing.T) {
	dir := newInstall(t)
	if !runKilled(t, dir, 3) {
		t.Fatal("the restore was not cut off")
	}
	fail := errors.New("the disk is gone")
	t.Cleanup(func() { step = func() error { return nil } })
	step = func() error { return fail }
	for range 2 {
		if err := Recover(filepath.Join(dir, "config")); !errors.Is(err, fail) || !errors.Is(err, ErrUnfinished) {
			t.Fatalf("Recover = %v, want ErrUnfinished and the reason", err)
		}
	}
	step = func() error { return nil }
	if err := Recover(filepath.Join(dir, "config")); err != nil {
		t.Fatal(err)
	}
	if got := filesUnder(t, dir); !maps.Equal(got, filesAfter) {
		t.Errorf("after the last try = %v, want %v", got, filesAfter)
	}
}

// A log from the backup holds rows that its database lacks.
func TestRemoveDatabaseLogsKeepsTheBackupsOwn(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"app.db", "app.db-wal", "app.db-shm", "app.db-journal", "app.db-notes"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	swap, err := NewSwap(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer swap.Abort()
	if err = errors.Join(
		swap.Write(root, "app.db", strings.NewReader("new"), 0o600),
		swap.Write(root, "app.db-wal", strings.NewReader("new"), 0o600),
		swap.RemoveDatabaseLogs(root, "app.db"),
		swap.Commit(),
	); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"app.db": "new", "app.db-wal": "new", "app.db-notes": "old"}
	if got := filesUnder(t, dir); !maps.Equal(got, want) {
		t.Errorf("after the restore = %v, want %v", got, want)
	}
}
