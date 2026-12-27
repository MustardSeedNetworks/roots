// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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
	envTimes    = "SUPPORTBUNDLE_OWN_TIMES" // each file keeps the time it was written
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
	swap, err := NewReplacement(filepath.Join(dir, "config"))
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
	if os.Getenv(envTimes) == "" {
		setOneTime(t, dir)
	}
	return swap.Commit()
}

// setOneTime gives every file under dir the same time. A new file and its original
// have the same size here too, so nothing of that tells them apart.
func setOneTime(t *testing.T, dir string) {
	t.Helper()
	when := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	for name := range filesUnder(t, dir) {
		if err := os.Chtimes(filepath.Join(dir, filepath.FromSlash(name)), when, when); err != nil {
			t.Fatal(err)
		}
	}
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
// what a disk loses that had not written its cache. All files have the same size and
// time, and it has to work as well where the files' numbers are not known.
func TestKillAtEveryStep(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		failAt   int
		numbered bool
	}{
		{"goes through", 0, true},
		{"fails at its last rename", 9, true},
		{"goes through, without numbers", 0, false},
		{"fails at its last rename, without numbers", 9, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fail := envFailAt + "=" + strconv.Itoa(tt.failAt)
			outcomes := map[string]bool{}
			for first := 1; ; first++ {
				if !runKilled(t, newInstall(t), first, fail) {
					break
				}
				for second := 1; ; second++ {
					again := newInstall(t)
					runKilled(t, again, first, fail)
					if !tt.numbered {
						forgetNumbers(t, filepath.Join(again, "config"))
					}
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

// forgetNumbers takes the files' numbers out of the record in dir, if there is one,
// and returns it. So it looks where the system does not give them.
func forgetNumbers(t *testing.T, dir string) record {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	var doc record
	for _, name := range recordNames {
		data, err := root.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = json.Unmarshal(data, &doc)
		}
		for i := range doc.Files {
			doc.Files[i].Original.ID, doc.Files[i].New.ID = 0, 0
		}
		if err == nil {
			data, err = json.Marshal(doc)
		}
		if err = errors.Join(err, root.WriteFile(name, data, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	return doc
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
	if _, err := NewReplacement(dir); !errors.Is(err, ErrUnfinished) {
		t.Errorf("NewReplacement = %v, want ErrUnfinished", err)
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
	swap, err := NewReplacement(dir)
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

// Something other than the restore, a virus scanner for instance, takes a file
// away after the power failed. The restore is then finished with every file, or
// undone with every file, or refused with every copy kept.
func TestRecoverWhenAFileHasGone(t *testing.T) {
	t.Parallel()
	const (
		recorded  = 1
		wentAside = 2
		installed = 3
	)
	side := func(tag string) func(string) bool {
		return func(name string) bool {
			dest, found, ok := parseSide(filepath.Base(name))
			return ok && found == tag && dest == "app.json"
		}
	}
	live := func(name string) bool { return name == filepath.Join("config", "app.json") }
	for name, tt := range map[string]struct {
		killAt  int
		gone    func(string) bool
		touched bool // the one that is left has another time since
		want    map[string]string
	}{
		"the new one, before its original went aside":               {recorded, side(stagedTag), false, filesBefore},
		"the new one, before its original went aside, touched":      {recorded, side(stagedTag), true, filesBefore},
		"the new one, after its original went aside":                {wentAside, side(stagedTag), false, filesBefore},
		"the new one, after it was installed":                       {installed, live, false, filesBefore},
		"the original, after its new one was installed":             {installed, side(asideTag), false, filesAfter},
		"the original, after its new one was installed and touched": {installed, side(asideTag), true, filesAfter},
	} {
		for times, env := range map[string]string{"one time": "", "own times": envTimes + "=1"} {
			t.Run(name+", "+times, func(t *testing.T) {
				t.Parallel()
				dir := newInstall(t)
				if !runKilled(t, dir, tt.killAt, env) {
					t.Fatal("the restore was not cut off")
				}
				removed := 0
				for file := range filesUnder(t, dir) {
					if tt.gone(filepath.FromSlash(file)) {
						removed++
						if err := os.Remove(filepath.Join(dir, file)); err != nil {
							t.Fatal(err)
						}
					}
				}
				if removed != 1 {
					t.Fatalf("%d files taken away, want 1 of %v", removed, filesUnder(t, dir))
				}
				if tt.touched {
					now := time.Now()
					if err := os.Chtimes(filepath.Join(dir, "config", "app.json"), now, now); err != nil {
						t.Fatal(err)
					}
				}
				if err := Recover(filepath.Join(dir, "config")); err != nil {
					t.Fatal(err)
				}
				if got := filesUnder(t, dir); !maps.Equal(got, tt.want) {
					t.Errorf("after the start = %v, want %v", got, tt.want)
				}
			})
		}
	}
}

// Without the files' numbers, two that look the same cannot be told apart. Once one
// of them has gone, the other is neither used nor removed.
func TestRecoverRefusesAFileItCannotTell(t *testing.T) {
	dir := newInstall(t)
	if !runKilled(t, dir, 1) {
		t.Fatal("the restore was not cut off")
	}
	config := filepath.Join(dir, "config")
	for _, file := range forgetNumbers(t, config).Files {
		if file.Dir == 0 && file.Name == "app.json" {
			if err := os.Remove(filepath.Join(config, file.Staged)); err != nil {
				t.Fatal(err)
			}
		}
	}
	before := filesUnder(t, dir)
	for range 2 {
		err := Recover(config)
		if !errors.Is(err, ErrUnfinished) || !errors.Is(err, errCannotTell) {
			t.Fatalf("Recover = %v, want a refusal", err)
		}
		assertGiveUpAdvice(t, err, filepath.Join(config, recordInstall))
		if after := filesUnder(t, dir); !maps.Equal(after, before) {
			t.Errorf("the refusal changed the files to %v", after)
		}
	}
}

// assertGiveUpAdvice looks for the record's own path, and that the service comes last.
func assertGiveUpAdvice(t *testing.T, err error, path string) {
	t.Helper()
	if _, statErr := os.Lstat(path); statErr != nil {
		t.Errorf("the record it should name: %v", statErr)
	}
	want := "Delete " + path + ", then restore a backup, and only then start the service"
	if !strings.Contains(err.Error(), want) {
		t.Errorf("Recover = %v, want the advice %q", err, want)
	}
}

// A record that a later start could not read is refused while nothing has changed.
func TestARestoreWithTooLongARecordDoesNotBegin(t *testing.T) {
	allowed := maxRecordBytes
	t.Cleanup(func() { maxRecordBytes = allowed })
	maxRecordBytes = 200
	dir := newInstall(t)
	if err := restoreAll(t, dir); err == nil || !strings.Contains(err.Error(), "more than the 200 allowed") {
		t.Errorf("Commit = %v, want a refusal", err)
	}
	if got := filesUnder(t, dir); !maps.Equal(got, filesBefore) {
		t.Errorf("the refusal left %v, want %v", got, filesBefore)
	}
}

func TestIsNew(t *testing.T) {
	original, fresh := stamp{Size: 3, ModTime: 10, ID: 1}, stamp{Size: 3, ModTime: 20, ID: 2}
	twin := stamp{Size: 3, ModTime: 10, ID: 2}
	with := func(s stamp, id uint64) stamp { s.ID = id; return s }
	at := func(s stamp, modTime int64) stamp { s.ModTime = modTime; return s }
	for name, tt := range map[string]struct {
		found, fresh stamp
		want         bool
		err          error
	}{
		"the original":                           {original, fresh, false, nil},
		"the new one":                            {fresh, fresh, true, nil},
		"the original of two that look alike":    {original, twin, false, nil},
		"the new one of two that look alike":     {twin, twin, true, nil},
		"the original, touched":                  {at(original, 30), fresh, false, nil},
		"the new one, touched":                   {at(fresh, 30), fresh, true, nil},
		"the original, numbered anew":            {with(original, 7), fresh, false, nil},
		"the new one, numbered anew":             {with(fresh, 7), fresh, true, nil},
		"the original, with the new one's":       {with(original, 2), fresh, false, errCannotTell},
		"the new one, with the original's":       {with(fresh, 1), fresh, false, errCannotTell},
		"two that look alike, numbered anew":     {with(original, 7), twin, false, errCannotTell},
		"another file":                           {stamp{Size: 9, ModTime: 9, ID: 9}, fresh, false, errCannotTell},
		"the original, where no file is counted": {with(original, 0), fresh, false, nil},
	} {
		if got, err := isNew(tt.found, original, tt.fresh); got != tt.want || !errors.Is(err, tt.err) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

// The new file and the original of another one are gone, so neither way is left.
// Nothing is removed, however often it is tried.
func TestRecoverKeepsEveryCopyWhenNeitherWayIsLeft(t *testing.T) {
	dir := newInstall(t)
	if !runKilled(t, dir, 4) { // the first file is installed, the second one's original aside
		t.Fatal("the restore was not cut off")
	}
	for file := range filesUnder(t, dir) {
		dest, tag, ok := parseSide(filepath.Base(file))
		if ok && (dest == "app.json" && tag == asideTag || dest == "keyring" && tag == stagedTag) {
			if err := os.Remove(filepath.Join(dir, file)); err != nil {
				t.Fatal(err)
			}
		}
	}
	copies := func() []string {
		var all []string
		for file, content := range filesUnder(t, dir) {
			if !slices.Contains(recordNames, filepath.Base(file)) {
				all = append(all, content)
			}
		}
		slices.Sort(all)
		return all
	}
	before := copies()
	for range 2 {
		err := Recover(filepath.Join(dir, "config"))
		if !errors.Is(err, ErrUnfinished) || !errors.Is(err, errOriginalGone) {
			t.Fatalf("Recover = %v, want a refusal that names the file", err)
		}
		assertGiveUpAdvice(t, err, filepath.Join(dir, "config", recordUndo))
		if after := copies(); !slices.Equal(after, before) {
			t.Errorf("the copies are %v, and were %v", after, before)
		}
	}
}

// The originals are about to be removed, and a restored file has gone.
func TestRecoverKeepsTheOnlyCopyLeft(t *testing.T) {
	dir := newInstall(t)
	root, err := os.OpenRoot(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	aside := ".app.json.pre-restore-" + random26
	recordOf(t, root.Name(), record{Dirs: []string{"."}, Files: []recordFile{{
		Name: "app.json", Staged: ".app.json.restore-" + random26, Aside: aside, Existed: true,
	}}})
	if err = errors.Join(root.Rename(recordInstall, recordClean), root.Rename("app.json", aside)); err != nil {
		t.Fatal(err)
	}
	if err = Recover(root.Name()); !errors.Is(err, ErrUnfinished) || !strings.Contains(err.Error(), aside) {
		t.Errorf("Recover = %v, want a refusal that names %s", err, aside)
	}
	if data, readErr := root.ReadFile(aside); readErr != nil || string(data) != "old" {
		t.Errorf("the original = %q (%v)", data, readErr)
	}
}

// The log of a database that stays holds rows of its own.
func TestRemoveDatabaseLogsNeedsTheDatabase(t *testing.T) {
	dir := newInstall(t)
	root, err := os.OpenRoot(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	swap, err := NewReplacement(root.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer swap.Abort()
	if err = swap.Write(root, "app.db-wal", strings.NewReader("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = swap.RemoveDatabaseLogs(root, "app.db"); err == nil {
		t.Error("the logs of a database that stays were marked for deletion")
	}
}

// Where a name in another case is another file, both would have to go, and where
// it is the same one, neither may. Nothing tells which it is, so it is refused.
func TestRemoveDatabaseLogsRefusesAnotherCase(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	swap, err := NewReplacement(root.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer swap.Abort()
	if err = errors.Join(
		swap.Write(root, "app.db", strings.NewReader("new"), 0o600),
		swap.Write(root, "APP.DB-WAL", strings.NewReader("new"), 0o600),
	); err != nil {
		t.Fatal(err)
	}
	if err = swap.RemoveDatabaseLogs(root, "app.db"); err == nil {
		t.Error("a log in another case passed for the database's own")
	}
}

// A copy of an earlier restore's files that cannot be removed keeps its record. A
// start goes on without it, and another restore does not begin.
func TestALeftoverStopsOnlyTheNextRestore(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	aside := ".app.db.pre-restore-" + random26
	if err = errors.Join(
		root.WriteFile("app.db", []byte("new"), 0o600),
		root.WriteFile(aside, []byte("old"), 0o600),
	); err != nil {
		t.Fatal(err)
	}
	recordOf(t, dir, record{Dirs: []string{"."}, Files: []recordFile{{
		Name: "app.db", Staged: ".app.db.restore-" + random26, Aside: aside, Existed: true,
	}}})
	if err = root.Rename(recordInstall, recordClean); err != nil {
		t.Fatal(err)
	}
	whole, err := root.ReadFile(recordClean)
	if err == nil {
		err = root.WriteFile(recordClean, whole[:len(whole)/2], 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = Recover(dir); err != nil {
		t.Errorf("Recover = %v, and the files are whole", err)
	}
	clean := filepath.Join(dir, recordClean)
	if _, err = NewReplacement(dir); !errors.Is(err, errLeftover) || !strings.Contains(err.Error(), clean) {
		t.Errorf("NewReplacement = %v, want a refusal that names %s", err, clean)
	}
	if err = root.WriteFile(recordClean, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	swap, err := NewReplacement(dir)
	if err != nil {
		t.Fatal(err)
	}
	swap.Abort()
	if got := filesUnder(t, dir); !maps.Equal(got, map[string]string{"app.db": "new"}) {
		t.Errorf("left %v", got)
	}
}

// The new files of a second restore have the content of the ones they replace.
// Finishing it has to tell them apart all the same.
func TestTheSameBackupIsRestoredTwice(t *testing.T) {
	dir := newInstall(t)
	if err := restoreAll(t, dir); err != nil {
		t.Fatal(err)
	}
	if err := restoreAll(t, dir); err != nil {
		t.Fatalf("the second restore = %v", err)
	}
	if !runKilled(t, dir, 3) {
		t.Fatal("the third restore was not cut off")
	}
	if err := Recover(filepath.Join(dir, "config")); err != nil {
		t.Fatal(err)
	}
	if got := filesUnder(t, dir); !maps.Equal(got, filesAfter) {
		t.Errorf("after restoring the same backup again = %v, want %v", got, filesAfter)
	}
}
