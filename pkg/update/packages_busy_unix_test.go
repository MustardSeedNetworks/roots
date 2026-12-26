// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

const (
	holdPackagesEnv = "UPDATE_TEST_HOLD_PACKAGES"
	heldLock        = "lock-frontend"
)

// TestHoldPackages is another program that changes packages: it holds the lock until its
// input ends. The lock is in the directory it runs in.
func TestHoldPackages(t *testing.T) {
	if os.Getenv(holdPackagesEnv) == "" {
		t.Skip("run by packageLock")
	}
	file, err := os.OpenFile(heldLock, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err = syscall.FcntlFlock(file.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK}); err != nil {
		t.Fatal(err)
	}
	fmt.Println("held")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// packageLock is a lock that another process holds, until the test ends. The test says
// whether the updater comes across it.
type packageLock struct {
	path string
	pid  int
	held bool
}

func (l *packageLock) locks() []string {
	if l.held {
		return []string{l.path}
	}
	return []string{l.path + ".free", l.path + ".missing"}
}

func holdPackages(t *testing.T) *packageLock {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	l := &packageLock{path: filepath.Join(t.TempDir(), heldLock)}
	writeFile(t, l.path+".free", "")
	child := exec.CommandContext(t.Context(), exe, "-test.run=^TestHoldPackages$")
	child.Dir, child.Env = filepath.Dir(l.path), append(os.Environ(), holdPackagesEnv+"=1")
	in, inErr := child.StdinPipe()
	out, outErr := child.StdoutPipe()
	if err = errors.Join(inErr, outErr, child.Start()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = errors.Join(in.Close(), child.Wait()) })
	if line, readErr := bufio.NewReader(out).ReadString('\n'); line != "held\n" {
		t.Fatalf("the other program said %q, %v", line, readErr)
	}
	l.pid = child.Process.Pid
	return l
}

// lateLock is a package manager that another program locks just before the updater's
// command, which therefore fails.
type lateLock struct {
	*fakeMethod

	lock *packageLock
	free *bool
}

func (m lateLock) Apply(ctx context.Context, path string) error {
	return m.install(func() error { return m.fakeMethod.Apply(ctx, path) })
}

func (m lateLock) Reapply(ctx context.Context, path string) error {
	return m.install(func() error { return m.fakeMethod.Reapply(ctx, path) })
}

func (m lateLock) install(install func() error) error {
	if *m.free {
		return install()
	}
	m.lock.held = true
	m.calls = append(m.calls, "refused")
	return errors.New("exit status 2")
}

// The updater alone is ended after each step, and then somebody installs packages for a
// while. Until that is over the repeated runs stop nothing, change nothing and count no
// try, and a service whose release and data belong together runs. The first run after it
// finishes what was begun, a rollback too.
func TestARepeatedRunWaitsForThePackageManager(t *testing.T) {
	undo := func(t *testing.T) *fixture {
		f := beforeUpdate(t)
		askForInstall(t, f, update.TriggerRequest)
		f.healthy = func(version string) bool { return version != "0.29.0" }
		return f
	}
	forward := func(t *testing.T) *fixture {
		f := beforeUpdate(t)
		askForInstall(t, f, update.TriggerRequest)
		return f
	}
	back := func(t *testing.T) *fixture {
		f := updated(t)
		requestRollback(t, f.dataDir)
		return f
	}
	fails := func(t *testing.T) *fixture {
		f := back(t)
		f.healthy = func(version string) bool { return version != "0.28.0" }
		return f
	}
	for name, tt := range map[string]struct {
		begin        func(*testing.T) *fixture
		before, ends string
		// late is how many runs find the lock free and lose it.
		late int
	}{
		"update":              {begin: forward, before: "0.28.0"},
		"undoing":             {begin: undo, before: "0.28.0", ends: "0.28.0"},
		"rollback":            {begin: back, before: "0.29.0", ends: "0.28.0"},
		"rollback that fails": {begin: fails, before: "0.29.0", ends: "0.29.0"},
		"update, taken late":  {begin: forward, before: "0.28.0", late: 2},
		"undoing, taken late": {begin: undo, before: "0.28.0", ends: "0.28.0", late: 2},
		"rollback, taken late": {
			begin: back, before: "0.29.0", ends: "0.28.0", late: 2,
		},
		"rollback that fails, taken late": {begin: fails, before: "0.29.0", ends: "0.29.0", late: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			lock := holdPackages(t)
			waits, started, stayed := 0, 0, 0
			for at := 1; ; at++ {
				lock.held = false
				f := tt.begin(t)
				f.method.onStart = func() { startsOnItsData(t, f, lock, tt.before) }
				update.SetPackageLocks(f.updater, lock.locks)
				c := update.CLI{
					Product: f.updater.Product, Running: tt.before, DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
					LockDir: f.updater.LockDir, Log: slog.New(slog.DiscardHandler), Out: io.Discard,
				}
				update.SetUpdater(&c, f.updater)
				if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil { // the first since the boot
					t.Fatal(err)
				}
				count := 0
				step := func() {
					if count++; count == at {
						panic(powerCut{})
					}
				}
				f.updater.Method = steppedMethod{f.method, step}
				if !cutAt(t, f.updater, step) {
					break
				}
				c.Running = afterCut(f, tt.before)
				f.updater.Running = c.Running
				if !f.unfinished() {
					continue // nothing needs a package
				}
				up := func() bool {
					n := len(f.method.calls)
					return n == 0 || f.method.calls[n-1] != "stop" && f.method.calls[n-1] != "refused"
				}
				wasUp, calls := up(), len(f.method.calls)
				free := false
				f.updater.Method = lateLock{f.method, lock, &free}
				lock.held = tt.late == 0
				waited := false
				runs := 5
				if tt.late > 0 {
					runs = tt.late // more undoings that are cut off in a row are left to an administrator
				}
				for run := range runs {
					err := c.RunPrivileged(t.Context(), update.Args{Settle: true})
					did := f.method.calls[calls:]
					waiting := lock.held && f.unfinished() // what is left can need no package
					waited = waited || waiting
					if waiting && triesCounted(t, f) != 0 {
						t.Errorf("step %d, run %d: a try was counted: %v, unfinished: %v, %v", at, run, err, f.unfinished(), f.method.calls)
					}
					if tt.late > 0 && waiting && tt.before == "0.29.0" && (err == nil || !strings.Contains(err.Error(), "the next run goes on with it")) {
						t.Errorf("step %d, run %d: a rollback that is not finished says %v", at, run, err)
					}
					if tt.late == 0 && f.unfinished() && (err != nil || slices.ContainsFunc(did, func(call string) bool { return call != "start" }) || len(did) > 1) {
						t.Errorf("step %d, run %d = %v, and it did %v", at, run, err, did)
					}
					if tt.late > 0 {
						lock.held = false // it is over when the next run looks, and comes again
					}
				}
				if !waited {
					continue // it was finished without a package
				}
				waits++
				switch {
				case wasUp && tt.late == 0 && !up():
					t.Errorf("step %d: the service is down: %v", at, f.method.calls)
				case !wasUp && up():
					started++
				case !up():
					stayed++
				}
				free, lock.held = true, false
				err := c.RunPrivileged(t.Context(), update.Args{Settle: true})
				if f.unfinished() || !up() {
					t.Errorf("step %d: once packages could be changed, Run = %v, unfinished: %v, %v", at, err, f.unfinished(), f.method.calls)
				}
				if got := f.read(t, "installed"); tt.ends != "" && got != "v"+tt.ends {
					t.Errorf("step %d: %s is installed, want %s: %v", at, got, tt.ends, f.method.calls)
				}
				if err = update.CheckState(f.updater.Product, f.dataDir); err != nil {
					t.Errorf("step %d: the service may not start: %v", at, err)
				}
				if _, err = os.Lstat(filepath.Join(filepath.Dir(f.dataDir), ".widget-updating", "waiting.json")); err == nil {
					t.Errorf("step %d: the note that a run waits is still there", at)
				}
			}
			t.Logf("%d cuts waited; the service was started after %d, and stayed down after %d", waits, started, stayed)
			if waits == 0 {
				t.Error("no run had to wait, so this shows nothing")
			}
		})
	}
}

// startsOnItsData fails the test if, while lock is held, the installed release starts on data
// of two versions or on the other one's. The newer release brings the data up to date as it
// starts, which is right until they were put back for the older one. A run that packages do
// not keep out tries that release on those too, before it goes on, and an undoing
// after that puts the older data back once more.
func startsOnItsData(t *testing.T, f *fixture, lock *packageLock, before string) {
	t.Helper()
	db := filepath.Join(f.dataDir, "widget.db")
	data, err := os.ReadFile(db)
	if err = errors.Join(err, update.CheckState(f.updater.Product, f.dataDir)); err != nil {
		t.Errorf("started on data that are not whole: %v, %v", err, f.method.calls)
	}
	mark, _ := os.ReadFile(filepath.Join(f.dataDir, update.LiveName))
	switch installed := afterCut(f, before); {
	case !lock.held && installed == "0.29.0":
		writeFile(t, db, "migrated")
	case installed == "0.28.0" && string(data) != "results":
		t.Errorf("0.28.0 started on %q: %v", data, f.method.calls)
	case installed == "0.29.0" && strings.Contains(string(mark), "older"):
		t.Errorf("0.29.0 started on the data put back for 0.28.0: %v", f.method.calls)
	case installed == "0.29.0":
		writeFile(t, db, "migrated")
	}
}

// A damaged mark does not say whose data are live, so nothing is started on them while
// packages cannot be changed.
func TestARunThatWaitsStartsNothingOnDataInDoubt(t *testing.T) {
	lock := holdPackages(t)
	for name, before := range map[string]string{"undoing": "0.28.0", "rollback": "0.29.0"} {
		t.Run(name, func(t *testing.T) {
			doubted := 0
			for at := 1; ; at++ {
				lock.held = false
				var f *fixture
				if before == "0.29.0" {
					f = updated(t)
					requestRollback(t, f.dataDir)
				} else {
					f = beforeUpdate(t)
					askForInstall(t, f, update.TriggerRequest)
					f.healthy = func(version string) bool { return version != "0.29.0" }
				}
				update.SetPackageLocks(f.updater, lock.locks)
				count := 0
				step := func() {
					if count++; count == at {
						panic(powerCut{})
					}
				}
				f.updater.Method = steppedMethod{f.method, step}
				if !cutAt(t, f.updater, step) {
					break
				}
				live := filepath.Join(f.dataDir, update.LiveName)
				if _, err := os.Lstat(live); err != nil || !f.unfinished() {
					continue
				}
				doubted++
				writeFile(t, live, "{")
				f.updater.Method, f.updater.Running = f.method, afterCut(f, before)
				lock.held = true
				calls := len(f.method.calls)
				_, err := f.updater.Run(t.Context())
				if did := f.method.calls[calls:]; err == nil || len(did) != 0 {
					t.Errorf("step %d: Run = %v, and it did %v", at, err, did)
				}
			}
			if doubted == 0 {
				t.Error("no cut left the data in doubt, so this shows nothing")
			}
		})
	}
}

// A rollback that has not begun is refused before the service is stopped.
func TestARollbackIsRefusedWhilePackagesChange(t *testing.T) {
	lock := holdPackages(t)
	f := updated(t)
	requestRollback(t, f.dataDir)
	update.SetPackageLocks(f.updater, lock.locks)
	c := update.CLI{
		Product: f.updater.Product, Running: "0.29.0", DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
		LockDir: f.updater.LockDir, SetupComplete: func() (bool, error) { return true, nil }, Log: slog.New(slog.DiscardHandler), Out: io.Discard,
	}
	update.SetUpdater(&c, f.updater)
	lock.held = true
	if err := c.RunPrivileged(t.Context(), update.Args{Scheduled: true}); err != nil {
		t.Errorf("Run = %v", err)
	}
	if len(f.method.calls) != 0 || f.unfinished() || f.read(t, "widget.db") != "migrated" {
		t.Errorf("it changed something: %v, unfinished: %v", f.method.calls, f.unfinished())
	}
	st, _, err := update.LoadStatus(f.dataDir)
	if err != nil || st.Outcome != update.OutcomeRollbackRefused || !strings.Contains(st.Error, fmt.Sprintf("process %d", lock.pid)) ||
		!strings.Contains(st.Error, "Nothing was changed.") {
		t.Errorf("status = %+v, %v", st, err)
	}
	lock.held = false
	requestRollback(t, f.dataDir)
	if got, runErr := f.updater.Run(t.Context()); runErr != nil || got != "0.28.0" {
		t.Errorf("asked again, Run = %q, %v", got, runErr)
	}
}

func triesCounted(t *testing.T, f *fixture) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(f.dataDir), ".widget-updating", "settling.json"))
	var counted struct {
		Tries int `json:"tries"`
	}
	if err = errors.Join(err, json.Unmarshal(raw, &counted)); err != nil {
		t.Fatal(err)
	}
	return counted.Tries
}

// A lock that is held for long is named, with its holder, once an hour.
func TestALockThatIsHeldForLongIsNamedOnceAnHour(t *testing.T) {
	lock := holdPackages(t)
	f := beforeUpdate(t)
	askForInstall(t, f, update.TriggerRequest)
	update.SetPackageLocks(f.updater, lock.locks)
	if !cutAt(t, f.updater, func() {
		if f.unfinished() {
			panic(powerCut{})
		}
	}) {
		t.Fatal("the update was not ended")
	}
	var logged bytes.Buffer
	c := update.CLI{
		Product: f.updater.Product, Running: "0.28.0", DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust,
		LockDir: f.updater.LockDir, Log: slog.New(slog.NewTextHandler(&logged, nil)), Out: io.Discard,
	}
	update.SetUpdater(&c, f.updater)
	lock.held = true
	settle := func() string {
		logged.Reset()
		if err := c.RunPrivileged(t.Context(), update.Args{Settle: true}); err != nil {
			t.Fatal(err)
		}
		return logged.String()
	}
	settle()
	if got := settle(); got != "" {
		t.Errorf("a run that waits said %q", got)
	}
	note := filepath.Join(filepath.Dir(f.dataDir), ".widget-updating", "waiting.json")
	raw, err := os.ReadFile(note)
	var waiting map[string]any
	if err = errors.Join(err, json.Unmarshal(raw, &waiting)); err != nil {
		t.Fatal(err)
	}
	waiting["since"] = time.Now().Add(-2 * time.Hour)
	if raw, err = json.Marshal(waiting); err != nil {
		t.Fatal(err)
	}
	writeFile(t, note, string(raw))
	if got := settle(); strings.Count(got, "\n") != 1 || !strings.Contains(got, fmt.Sprintf("process %d", lock.pid)) || !strings.Contains(got, lock.path) {
		t.Errorf("after two hours a run said %q", got)
	}
	if got := settle(); got != "" {
		t.Errorf("the run after that said %q", got)
	}
}
