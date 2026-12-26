// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// migrating is a service whose new release changes the state when it starts.
type migrating struct {
	steppedMethod

	f        *fixture
	t        *testing.T
	migrated *bool
}

func (m migrating) Start(ctx context.Context) error {
	if afterCut(m.f, "0.28.0") == "0.29.0" {
		for name, body := range map[string]string{
			"lists/list.json": "new", "notes.txt": "new", "auth/account": "new", "widget.db": "migrated", "added": "new",
		} {
			path := filepath.Join(m.f.dataDir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				m.t.Fatal(err)
			}
			writeFile(m.t, path, body)
		}
		*m.migrated = true
	}
	return m.steppedMethod.Start(ctx)
}

func beforeUpdate(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.updater.Product.KeepOnRollback = []string{"lists", "notes.txt"}
	for _, dir := range []string{"lists", "auth"} {
		if err := os.Mkdir(filepath.Join(f.dataDir, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"lists/list.json", "notes.txt", "auth/account"} {
		writeFile(t, filepath.Join(f.dataDir, filepath.FromSlash(name)), "old")
	}
	return f
}

// sameOnWindows skips a case about a data directory that cannot be swapped in one
// step. On Windows none can be, so there the plain case is this one already.
func sameOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" && (strings.Contains(t.Name(), "one_by_one") || strings.Contains(t.Name(), "no_exchange")) {
		t.Skip("the plain case takes the same path here")
	}
}

// The power can fail anywhere in an update, or while a failed one is undone.
// The next run, with no release to offer and no network, leaves one version's
// state and release, and a service that was started on them. An update that was
// kept can then be rolled back.
func TestUpdateCutShortAnywhereIsSettled(t *testing.T) {
	for name, unhealthy := range map[string]string{
		"update": "", "update, one by one": "", "update, no exchange": "",
		"update that fails": "0.29.0", "update that fails, one by one": "0.29.0", "update that fails, no exchange": "0.29.0",
	} {
		t.Run(name, func(t *testing.T) {
			sameOnWindows(t)
			t.Parallel()
			steps, rolledBack := 1, 0
			for ; ; steps++ {
				f := beforeUpdate(t)
				f.healthy = func(version string) bool { return version != unhealthy }
				if strings.Contains(name, "one by one") {
					update.SetOneByOne(f.updater)
				}
				if strings.Contains(name, "no exchange") {
					update.SetNoExchange(f.updater)
				}
				f.updater.AfterRestore = adapting(t, f)
				count, migrated := 0, false
				step := func() {
					if count++; count == steps {
						panic(powerCut{})
					}
				}
				method := migrating{steppedMethod{f.method, step}, f, t, &migrated}
				f.updater.Method = method
				if !cutAt(t, f.updater, step) {
					break
				}
				f.assertLive(t, false)
				method.step = func() {}
				f.updater.Method = method
				assertSettled(t, f, steps, unhealthy, &migrated)
				if f.read(t, "installed") == "v0.29.0" {
					rolledBack++
					if _, offered, err := update.LoadRollbackPoint(f.dataDir, "0.29.0"); err != nil || !offered {
						t.Errorf("step %d: going back is offered = %v (%v)", steps, offered, err)
					}
					assertRollsBack(t, f, steps)
				}
				if t.Failed() {
					t.Fatalf("cut after step %d; calls %v", steps, f.method.calls)
				}
			}
			if steps < 6 {
				t.Fatalf("only %d steps: the test is not cutting where it thinks", steps)
			}
			if unhealthy == "" && rolledBack == 0 {
				t.Error("no settled update could be rolled back")
			}
		})
	}
}

// assertRollsBack undoes an update that was cut short and then settled.
func assertRollsBack(t *testing.T, f *fixture, step int) {
	t.Helper()
	kept := map[string]string{"lists/list.json": "", "notes.txt": ""}
	for name := range kept {
		kept[name] = f.read(t, filepath.FromSlash(name))
	}
	requestRollback(t, f.dataDir)
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
		t.Errorf("step %d: the rollback after it = %q, %v; want 0.28.0", step, got, err)
	}
	if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
		t.Errorf("step %d: after the rollback: %v", step, err)
	}
	kept["installed"], kept["auth/account"] = "v0.28.0", "old"
	for name, want := range kept {
		if got := f.read(t, filepath.FromSlash(name)); got != want {
			t.Errorf("step %d: after the rollback %s = %q, want %q", step, name, got, want)
		}
	}
}

func assertSettled(t *testing.T, f *fixture, step int, unhealthy string, migrated *bool) {
	t.Helper()
	// The host comes back and starts the service on whatever is there.
	if update.CheckState(f.updater.Product, f.dataDir) == nil {
		if err := f.updater.Method.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	f.updater.Running = afterCut(f, "0.28.0")
	f.updater.Source = fakeSource{latest: "v" + f.updater.Running}
	before := len(f.method.calls)
	got, err := f.updater.Run(t.Context())
	if err != nil && strings.Contains(err.Error(), "state copy is kept at") {
		t.Errorf("step %d: not settled: %v", step, err)
	}
	calls := f.method.calls[before:]
	if stopped := slices.Index(calls, "stop"); stopped >= 0 && calls[len(calls)-1] != "start" {
		t.Errorf("step %d: the service was left stopped: %v", step, calls)
	}

	installed := f.read(t, "installed")
	if installed == "v"+unhealthy {
		t.Errorf("step %d: ended on the release that does not start: %q, %v", step, got, err)
	}
	want := map[string]string{"widget.db": "results", "auth/account": "old"}
	if installed == "v0.29.0" {
		want = map[string]string{"widget.db": "migrated", "auth/account": "new"}
	}
	kept := "old"
	if *migrated {
		kept = "new"
	}
	want["lists/list.json"], want["notes.txt"] = kept, kept
	for name, body := range want {
		if state := f.read(t, filepath.FromSlash(name)); state != body {
			t.Errorf("step %d: on %s, %s = %q, want %q", step, installed, name, state, body)
		}
	}
	// Settled once: another run finds nothing to do.
	f.updater.Running = strings.TrimPrefix(installed, "v")
	f.updater.Source = fakeSource{latest: installed}
	if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrNotNewer) {
		t.Errorf("step %d: a third run = %v, want ErrNotNewer", step, err)
	}
	if f.method.halfInstalled {
		t.Errorf("step %d: the package manager was left halfway", step)
	}
	if held := heldFiles(t, f); len(held) != 0 {
		t.Errorf("step %d: room is still held: %v", step, held)
	}
}

// heldFiles are the files that hold room for going back.
func heldFiles(t *testing.T, f *fixture) (held []string) {
	t.Helper()
	err := filepath.WalkDir(filepath.Dir(f.dataDir), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(entry.Name(), "held-room") {
			held = append(held, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return held
}

// The service may have been saving for hours when an update that never went on
// is settled. What it saved is kept.
func TestAnUpdateCutBeforeItsInstallKeepsWhatWasSavedSince(t *testing.T) {
	f := beforeUpdate(t)
	f.updater.Method = steppedMethod{f.method, f.onceBegun}
	if !cutAt(t, f.updater, f.onceBegun) {
		t.Fatal("the update was not cut short")
	}
	f.updater.Method = f.method
	writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved since")
	f.updater.Source = fakeSource{latest: "v0.28.0"}
	if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("Run = %v, want the update reported as cut short", err)
	}
	if got := f.read(t, "widget.db"); got != "saved since" {
		t.Errorf("widget.db = %q; the settled update went back in time", got)
	}
	if left := f.leftovers(t); !slices.Equal(left, []string{".widget-rollback"}) {
		t.Errorf("left behind %v, want the record that an update began", left)
	}
}

// The same once the previous release is back on its state: only the tidying was
// cut off, and the service has been saving since.
func TestAnUndoneUpdateKeepsWhatWasSavedSince(t *testing.T) {
	for steps := 1; ; steps++ {
		f := beforeUpdate(t)
		f.healthy = func(version string) bool { return version != "0.29.0" }
		count := 0
		step := func() {
			if count++; count == steps {
				panic(powerCut{})
			}
		}
		f.updater.Method = steppedMethod{f.method, step}
		if !cutAt(t, f.updater, step) {
			return
		}
		if !slices.Contains(f.method.calls, "reapply v0.28.0") {
			continue
		}
		f.updater.Method = f.method
		writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved since")
		f.updater.Source = fakeSource{latest: "v0.28.0"}
		_, _ = f.updater.Run(t.Context())
		if got := f.read(t, "widget.db"); got != "saved since" {
			t.Fatalf("step %d: widget.db = %q; the settled update went back in time", steps, got)
		}
	}
}

// brokenInstall is a package manager that refuses every package.
type brokenInstall struct{ *fakeMethod }

func (brokenInstall) Apply(context.Context, string) error {
	return errors.New("the package was refused")
}

// The new release was up when its package was to be put on once more. If that
// fails, it runs on, and the next run tries again.
func TestAReleaseThatCannotBeRepairedRunsOn(t *testing.T) {
	seen := false
	for steps := 1; ; steps++ {
		f := beforeUpdate(t)
		count := 0
		step := func() {
			if count++; count == steps {
				panic(powerCut{})
			}
		}
		f.updater.Method = steppedMethod{f.method, step}
		if !cutAt(t, f.updater, step) {
			break
		}
		if f.updater.Running = afterCut(f, "0.28.0"); f.updater.Running != "0.29.0" {
			continue
		}
		f.updater.Method = brokenInstall{f.method}
		f.updater.Source = fakeSource{latest: "v0.29.0"}
		_, err := f.updater.Run(t.Context())
		if err == nil || !strings.Contains(err.Error(), "the package was refused") {
			continue // settled without the package
		}
		seen = true
		if last := f.method.calls[len(f.method.calls)-1]; last != "start" {
			t.Errorf("step %d: the service was left stopped: %v", steps, f.method.calls)
		}
		f.updater.Method = f.method
		if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
			t.Errorf("step %d: the next run = %q, %v; want 0.29.0 settled", steps, got, err)
		}
	}
	if !seen {
		t.Error("no repair was refused")
	}
}

// Anyone may be able to create a directory beside the data directory; one that
// is not the verb's own is not an attempt.
func TestAForeignAttemptIsIgnored(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test cannot create a directory another account owns")
	}
	f := beforeUpdate(t)
	dir := filepath.Join(filepath.Dir(f.dataDir), ".widget-update-planted")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "attempt.json"), `{"from":"0.27.0","to":"0.28.0"}`)
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Errorf("Run = %q, %v; want the update to go ahead", got, err)
	}
}
