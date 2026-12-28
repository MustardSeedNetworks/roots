// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// powerCut is what a test panics with to stop a rollback where it is: nothing
// the rollback would do about an error gets to run.
type powerCut struct{}

// steppedMethod counts each action on the service as a change too.
type steppedMethod struct {
	*fakeMethod

	step func()
}

func (m steppedMethod) Stop(ctx context.Context) error {
	defer m.step()
	return m.fakeMethod.Stop(ctx)
}

func (m steppedMethod) Reapply(ctx context.Context, path string) error {
	return m.cutInside(m.fakeMethod.Reapply(ctx, path))
}

func (m steppedMethod) Apply(ctx context.Context, path string) error {
	return m.cutInside(m.fakeMethod.Apply(ctx, path))
}

// cutInside is a step at which the release is in place and the package manager
// has not finished with it.
func (m steppedMethod) cutInside(err error) error {
	m.halfInstalled = true
	m.step()
	m.halfInstalled = false
	return err
}

func (m steppedMethod) Start(ctx context.Context) error {
	defer m.step()
	return m.fakeMethod.Start(ctx)
}

// keeping is an updated fixture whose product keeps lists and notes.txt. Both
// changed since the update, and a file that did not exist before it appeared.
func keeping(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.updater.Product.KeepOnRollback = []string{"lists", "notes.txt"}
	for _, dir := range []string{"lists", "auth"} {
		if err := os.Mkdir(filepath.Join(f.dataDir, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(f.dataDir, "lists", "list.json"), "old")
	writeFile(t, filepath.Join(f.dataDir, "auth", "account"), "old")
	writeFile(t, filepath.Join(f.dataDir, asideBefore), "damaged before")
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatalf("update: %v", err)
	}
	for name, body := range newerState() {
		writeFile(t, filepath.Join(f.dataDir, filepath.FromSlash(name)), body)
	}
	if err := update.SaveSettings(f.dataDir, update.Settings{Mode: update.ModeCheck}); err != nil {
		t.Fatal(err)
	}
	f.updater.Running = "0.29.0"
	f.method.calls = nil
	return f
}

// Files that could not be read and were set aside: before the update, and by the newer release.
const (
	asideBefore = "notes.txt.unread-20261201T080000Z"
	asideKept   = "notes.txt.unread-20261227T080000Z-2"
	asideOwn    = update.SettingsName + ".unread-20261227T080000Z"
	asideData   = "widget.db.unread-20261227T080000Z"
)

// newerState is what the newer release writes.
func newerState() map[string]string {
	return map[string]string{
		"lists/list.json": "new", "notes.txt": "new", "auth/account": "new", "widget.db": "migrated", "added": "new",
		asideKept: "damaged", asideOwn: "damaged", asideData: "damaged", "notes.txt.unread-mine": "not set aside",
	}
}

// assertState checks the whole data directory: everything from one version,
// and the kept entries and the update choice as they are now.
func (f *fixture) assertState(t *testing.T, old bool) {
	t.Helper()
	want := map[string]string{"widget.db": "migrated", "auth/account": "new"}
	if old {
		want = map[string]string{"widget.db": "results", "auth/account": "old"}
	}
	want["lists/list.json"], want["notes.txt"] = "new", "new"
	want[asideKept], want[asideOwn] = "damaged", "damaged" // like the file that each comes from
	for name, body := range want {
		if got := f.read(t, filepath.FromSlash(name)); got != body {
			t.Errorf("%s = %q, want %q", name, got, body)
		}
	}
	for _, name := range []string{"added", asideData, "notes.txt.unread-mine"} {
		_, err := os.Lstat(filepath.Join(f.dataDir, name))
		if gone := errors.Is(err, os.ErrNotExist); gone != old {
			t.Errorf("%s, added since the update: gone = %v, want %v", name, gone, old)
		}
	}
	if s, err := update.LoadSettings(f.dataDir); err != nil || s.Mode != update.ModeCheck {
		t.Errorf("update choice = %+v, %v; want the current one", s, err)
	}
}

// afterCut is the version whose binary the cut left installed, when before was
// installed at the start.
func afterCut(f *fixture, before string) string {
	running := before
	for _, call := range f.method.calls {
		if version, ok := strings.CutPrefix(call, "reapply v"); ok {
			running = version
		}
		if version, ok := strings.CutPrefix(call, "apply v"); ok {
			running = version
		}
	}
	return running
}

func TestRollbackKeepsWhatTheProductNames(t *testing.T) {
	f := keeping(t)
	for _, name := range []string{"lists", "notes.txt", asideBefore} {
		if _, err := os.Lstat(filepath.Join(rollbackDir(f), "state", name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the copy taken before the update holds %s: %v", name, err)
		}
	}
	requestRollback(t, f.dataDir)
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
		t.Fatalf("Run = %q, %v", got, err)
	}
	f.assertState(t, true)
	if got := f.read(t, asideBefore); got != "damaged before" {
		t.Errorf("%s = %q", asideBefore, got)
	}
	if got := f.keptData(asideData); got != "damaged" {
		t.Errorf("%s in the data that was replaced = %q, want it kept there", asideData, got)
	}
}

// A failed update is undone without putting the kept entries back either.
func TestUndoneUpdateKeepsWhatTheProductNames(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.updater.Product.KeepOnRollback = []string{"notes.txt"}
	f.healthy = func(version string) bool {
		if version == "0.29.0" {
			writeFile(t, filepath.Join(f.dataDir, "notes.txt"), "new")
		}
		return version != "0.29.0"
	}
	writeFile(t, filepath.Join(f.dataDir, "notes.txt"), "old")
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want ErrRolledBack", err)
	}
	if got := f.read(t, "notes.txt"); got != "new" {
		t.Errorf("notes.txt = %q, want it left alone", got)
	}
}

// A copy that still holds a kept entry, taken by a version that did not know
// to leave it out, does not bring it back.
func TestRollbackIgnoresAKeptEntryInAnOldCopy(t *testing.T) {
	f := keeping(t)
	old := filepath.Join(rollbackDir(f), "state", "notes.txt")
	writeFile(t, old, "old")
	requestRollback(t, f.dataDir)
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.assertState(t, true)
	if _, err := os.Lstat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the old copy is still on disk: %v", err)
	}
}

// An operator can keep an entry elsewhere, such as on another disk, with a link in its
// place. The link stays theirs through an update and a rollback, and what it leads to is
// neither copied nor put back.
func TestAKeptEntryThatIsALinkStays(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows data directory is a securedir tree, which holds no links")
	}
	ways := map[string]func(*update.Updater){
		"swapped": func(*update.Updater) {}, "one by one": update.SetOneByOne, "no exchange": update.SetNoExchange,
	}
	for name, way := range ways {
		for _, since := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, made after the update %v", name, since), func(t *testing.T) {
				f := beforeUpdate(t)
				way(f.updater)
				elsewhere := t.TempDir()
				link := func() {
					for _, kept := range []string{"lists", "notes.txt"} {
						in, out := filepath.Join(f.dataDir, kept), filepath.Join(elsewhere, kept)
						if err := errors.Join(os.Rename(in, out), os.Symlink(out, in)); err != nil {
							t.Fatal(err)
						}
					}
				}
				linked := func(when, want string) {
					t.Helper()
					for kept, file := range map[string]string{"lists": "lists/list.json", "notes.txt": "notes.txt"} {
						if to, err := os.Readlink(filepath.Join(f.dataDir, kept)); err != nil || to != filepath.Join(elsewhere, kept) {
							t.Errorf("%s, %s leads to %q (%v)", when, kept, to, err)
						}
						if got := f.read(t, filepath.FromSlash(file)); got != want {
							t.Errorf("%s, %s = %q, want %q", when, file, got, want)
						}
					}
				}
				if !since {
					link()
				}
				if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
					t.Fatalf("the update = %q, %v", got, err)
				}
				if since {
					link()
				}
				linked("after the update", "old")
				for file, body := range newerState() {
					writeFile(t, filepath.Join(f.dataDir, filepath.FromSlash(file)), body)
				}

				f.updater.Running = "0.29.0"
				requestRollback(t, f.dataDir)
				if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
					t.Fatalf("the rollback = %q, %v", got, err)
				}
				linked("after the rollback", "new")
				if got := f.read(t, filepath.Join("auth", "account")); got != "old" {
					t.Errorf("auth/account = %q, want the state from before the update", got)
				}
			})
		}
	}
}

func TestKeptNames(t *testing.T) {
	for name, ok := range map[string]bool{
		"list.json": true, "kept-lists": true, "logs": true,
		"": false, ".": false, "..": false, "update-mixed.json": false, "update-live.json": false, "a/b": false, `a\b`: false, "/etc": false, "c:": false, "lists.": false,
		".license": true, "..license": false, ".license.": false, "Lists": false, "run.lock": false, ".instance.lock": false, "update.json": false,
		"update-request.json": false, "update-status.json": false, "update-rollback.json": false,
	} {
		p := widget
		p.KeepOnRollback = []string{name}
		if err := p.Validate(); (err == nil) != ok {
			t.Errorf("Validate with %q kept = %v, want accepted: %v", name, err, ok)
		}
	}
	if slices.Contains([]string{"run.lock"}, update.RunLockName) != true {
		t.Errorf("the run lock is %q; this test refuses another name", update.RunLockName)
	}
}

// The power can fail after any change a rollback makes. Run again, whatever it
// is asked for, it ends with the state and the release of one version.
func TestRollbackCutShortAnywhereCanBeRunAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		unhealthy  string // a release that never comes up, so the rollback goes forward again
		install    bool   // the second run is an install request, not a rollback
		oneByOne   bool   // the data directory cannot be swapped in one step
		noExchange bool   // nor can it, which only the attempt shows
	}{
		"rollback":                         {},
		"asked to install":                 {install: true},
		"rollback that fails":              {unhealthy: "0.28.0"},
		"fails, then an install":           {unhealthy: "0.28.0", install: true},
		"rollback, one by one":             {oneByOne: true},
		"rollback that fails, one by one":  {unhealthy: "0.28.0", oneByOne: true},
		"rollback, no exchange":            {noExchange: true},
		"rollback that fails, no exchange": {unhealthy: "0.28.0", noExchange: true},
	} {
		t.Run(name, func(t *testing.T) {
			sameOnWindows(t)
			t.Parallel()
			steps := 1
			for ; ; steps++ {
				f := keeping(t)
				f.healthy = func(version string) bool { return version != tc.unhealthy }
				if tc.oneByOne {
					update.SetOneByOne(f.updater)
				}
				if tc.noExchange {
					update.SetNoExchange(f.updater)
				}
				f.updater.AfterRestore = adapting(t, f)
				requestRollback(t, f.dataDir)
				count := 0
				stepped := steppedMethod{fakeMethod: f.method}
				stepped.step = func() {
					if count++; count == steps {
						panic(powerCut{})
					}
				}
				f.updater.Method = stepped
				// The service's steps and the rollback's own share one count.
				cut := cutAt(t, f.updater, stepped.step)
				f.updater.Method = f.method
				if !cut {
					break
				}
				f.assertLive(t, true)
				// While the data are copied nobody may start the release, so CheckState can refuse here too.
				_, mixed := os.Lstat(filepath.Join(f.dataDir, update.MixedName))
				if mixed == nil && !tc.oneByOne && !tc.noExchange && runtime.GOOS != "windows" {
					t.Errorf("step %d: the data directory was not swapped in one step", steps)
				}
				assertSecondRun(t, f, steps, tc.install, tc.unhealthy)
				if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
					t.Errorf("step %d: the release still cannot start after the second run: %v", steps, err)
				}
				if t.Failed() {
					t.Fatalf("cut after step %d; calls %v", steps, f.method.calls)
				}
			}
			if steps < 12 {
				t.Fatalf("only %d steps: the test is not cutting where it thinks", steps)
			}
		})
	}
}

func cutAt(t *testing.T, u *update.Updater, step func()) (cut bool) {
	t.Helper()
	update.SetAfterStep(u, step)
	defer func() {
		update.SetAfterStep(u, nil)
		switch r := recover(); r.(type) {
		case nil:
		case powerCut:
			cut = true
		default:
			panic(r)
		}
	}()
	_, err := u.Run(t.Context())
	t.Logf("not cut off, Run = %v", err)
	return false
}

// onceBegun is a power cut at the first step at which the update counts as begun.
func (f *fixture) onceBegun() {
	if f.unfinished() {
		panic(powerCut{})
	}
}

// onceInstalling is one once the installation has begun too, so that the attempt can be undone.
func (f *fixture) onceInstalling() {
	if f.unfinished() && !f.untouched() {
		panic(powerCut{})
	}
}

// untouched reports that the update that is not finished has installed nothing.
func (f *fixture) untouched() bool {
	marks, _ := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "untouched.json"))
	return len(marks) > 0
}

// assertSecondRun runs the updater again after a cut, as the release the cut
// left installed.
func assertSecondRun(t *testing.T, f *fixture, step int, install bool, unhealthy string) {
	t.Helper()
	f.updater.Running = afterCut(f, "0.29.0")
	if update.CheckState(f.updater.Product, f.dataDir) == nil {
		boot(t, f)
	}
	_, pointErr := os.Lstat(filepath.Join(rollbackDir(f), "point.json"))
	started := pointErr == nil
	if install {
		// Nothing newer is offered, so an install that ran would change nothing.
		f.updater.Source = fakeSource{latest: "v" + f.updater.Running}
		if err := update.SaveRequest(f.dataDir, update.Request{
			Action: update.ActionInstall, Trigger: update.TriggerRequest,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Otherwise nobody asks again: the first request has to be enough.
	got, err := f.updater.Run(t.Context())
	switch {
	case unhealthy == "" && !install && started && (err != nil || got != "0.28.0"):
		t.Errorf("step %d: second run = %q, %v; want 0.28.0", step, got, err)
	case err != nil && strings.Contains(err.Error(), "state copy is kept at"):
		t.Errorf("step %d: second run could not restore: %v", step, err)
	}
	// Whichever way it went, one version's state and release.
	old := strings.HasPrefix(f.read(t, "installed"), "v0.28.0")
	if !install && old != (unhealthy == "") && f.updater.Running != "0.28.0" {
		t.Errorf("step %d: ended on the old release = %v", step, old)
	}
	f.assertState(t, old)
	if f.method.halfInstalled {
		t.Errorf("step %d: the package manager was left halfway", step)
	}
	for _, name := range []string{"state.restoring", "forward.json"} {
		if _, statErr := os.Lstat(filepath.Join(rollbackDir(f), name)); statErr == nil && pointExists(f) {
			t.Errorf("step %d: %s is left with its rollback point", step, name)
		}
	}
}

// boot is the host coming back: it starts the release the cut left installed,
// and a newer release changes whatever state it finds.
func boot(t *testing.T, f *fixture) {
	t.Helper()
	if f.updater.Running != "0.29.0" {
		return
	}
	for name, body := range newerState() {
		path := filepath.Join(f.dataDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, body)
	}
}

// adapting is a hook that marks the older state it was given. It fails the test
// when that state is the live one, or was changed since the update.
func adapting(t *testing.T, f *fixture) func(context.Context, string, string) error {
	t.Helper()
	return func(_ context.Context, newer, prepared string) error {
		if _, err := os.Stat(filepath.Join(newer, "installed")); err != nil {
			t.Errorf("the hook has no newer state: %v", err)
		}
		older, err := os.ReadFile(filepath.Join(prepared, "auth", "account"))
		if err != nil || string(older) != "old" || prepared == f.dataDir {
			t.Errorf("the hook was given %q in %s: %v", older, prepared, err)
		}
		return os.WriteFile(filepath.Join(prepared, "adapted"), nil, 0o600)
	}
}

// assertLive checks what a service would find if the host came back now: a
// mark that stops it, or the whole state of one version, which the hook has
// seen if it is the older one put back.
func (f *fixture) assertLive(t *testing.T, putBack bool) {
	t.Helper()
	if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
		if !errors.Is(err, update.ErrStateMixed) || !strings.Contains(err.Error(), f.updater.Product.RunUpdate()) {
			t.Errorf("CheckState = %v", err)
		}
		return
	}
	old := f.read(t, "widget.db") == "results"
	account := "new"
	if old {
		account = "old"
	}
	if got := f.read(t, filepath.Join("auth", "account")); got != account {
		t.Errorf("live: widget.db is old = %v beside auth/account = %q, with no mark", old, got)
	}
	_, added := os.Lstat(filepath.Join(f.dataDir, "added"))
	if (added != nil) != old {
		t.Errorf("live: widget.db is old = %v, the file added since is gone = %v, with no mark", old, added != nil)
	}
	if _, err := os.Lstat(filepath.Join(f.dataDir, "adapted")); old && putBack && err != nil {
		t.Errorf("live: older state that the hook has not seen: %v", err)
	}
	for _, name := range []string{"lists/list.json", "notes.txt"} {
		f.read(t, filepath.FromSlash(name))
	}
}

// TestRollbackCutShortEarlyReadsTheNewerStateAgain cuts a rollback off once the
// newer state is copied and nothing is replaced. The service then goes on, so
// that copy is not what the rollback has to carry over any more.
func TestRollbackCutShortEarlyReadsTheNewerStateAgain(t *testing.T) {
	f := keeping(t)
	exists := func(name string) bool {
		_, err := os.Lstat(filepath.Join(rollbackDir(f), name))
		return err == nil
	}
	requestRollback(t, f.dataDir)
	cut := cutAt(t, f.updater, func() {
		if exists("current") {
			panic(powerCut{})
		}
	})
	if !cut || exists("state.restoring") {
		t.Fatal("the rollback was not cut off where this test needs it")
	}
	writeFile(t, filepath.Join(f.dataDir, "auth", "account"), "newest")
	var carried []string
	f.updater.AfterRestore = func(_ context.Context, newer, _ string) error {
		b, err := os.ReadFile(filepath.Join(newer, "auth", "account"))
		carried = append(carried, string(b))
		return err
	}
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
		t.Fatalf("second run = %q, %v; want 0.28.0", got, err)
	}
	if !slices.Equal(carried, []string{"newest"}) {
		t.Errorf("the hook was given the accounts %v", carried)
	}
}

func pointExists(f *fixture) bool {
	_, err := os.Lstat(filepath.Join(rollbackDir(f), "point.json"))
	return err == nil
}

// The hook sees the newer state when a failed update is undone, and its error
// is reported.
func TestAfterRestoreOnAFailedUpdate(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.healthy = func(version string) bool { return version != "0.29.0" }
	var newer string
	f.updater.AfterRestore = func(_ context.Context, from, prepared string) error {
		b, err := os.ReadFile(filepath.Join(from, "installed"))
		newer = string(b)
		if got, readErr := os.ReadFile(filepath.Join(prepared, "installed")); string(got) != "v0.28.0" {
			t.Errorf("the hook was given %q to change: %v", got, readErr)
		}
		return err
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want ErrRolledBack", err)
	}
	if newer != "v0.29.0" {
		t.Errorf("the hook's newer state = %q", newer)
	}
	f.assertOnlyTheRecordIsLeft(t)
}

// On a disk that takes Lists and lists for the same name, a restored Lists would
// land on the kept lists. That is refused while nothing has been moved.
func TestARestoreThatWouldMeetAKeptEntryMovesNothing(t *testing.T) {
	f := keeping(t)
	prepared := t.TempDir()
	writeFile(t, filepath.Join(prepared, "Lists"), "restored")
	if _, err := os.Lstat(filepath.Join(f.dataDir, "Lists")); err != nil {
		t.Skip("this disk tells Lists from lists")
	}
	ready, err := os.OpenRoot(prepared)
	if err != nil {
		t.Fatal(err)
	}
	defer ready.Close()
	live, err := os.OpenRoot(f.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if incoming, outgoing, planErr := update.PlannedMoves(f.updater, ready, live); planErr == nil {
		t.Errorf("planned to move %v in and %v out", incoming, outgoing)
	}
}

// noInstall is the package manager of a host where nothing may be installed.
type noInstall struct {
	*fakeMethod

	t *testing.T
}

func (m noInstall) Apply(context.Context, string) error {
	m.t.Error("a package was installed over the later release")
	return nil
}

func (m noInstall) Reapply(ctx context.Context, path string) error { return m.Apply(ctx, path) }

// An operator may install a later release over an update or a rollback that got
// stuck, at any point of it. That release stays. If its service could start, it
// may have been saving since, and nothing replaces what it has saved; if not,
// it gets state of one version.
func TestALaterReleaseEndsWhatWasCutShort(t *testing.T) {
	newer := func(f *fixture) { update.SetNoExchange(f.updater) }
	for name, tc := range map[string]struct {
		start func(*testing.T) *fixture
		setUp func(*fixture)
	}{
		"rollback":                         {start: askedToRollBack, setUp: func(*fixture) {}},
		"rollback, no exchange":            {start: askedToRollBack, setUp: newer},
		"rollback that fails":              {start: failingRollback, setUp: func(*fixture) {}},
		"rollback that fails, no exchange": {start: failingRollback, setUp: newer},
		"update that fails":                {start: failingUpdate, setUp: func(*fixture) {}},
		"update that fails, no exchange":   {start: failingUpdate, setUp: newer},
	} {
		t.Run(name, func(t *testing.T) {
			sameOnWindows(t)
			t.Parallel()
			mixed, whole, onOlder := 0, 0, 0
			for steps := 1; ; steps++ {
				f := tc.start(t)
				tc.setUp(f)
				count := 0
				stepped := steppedMethod{fakeMethod: f.method}
				stepped.step = func() {
					if count++; count == steps {
						panic(powerCut{})
					}
				}
				f.updater.Method = stepped
				if !cutAt(t, f.updater, stepped.step) {
					break
				}
				f.updater.Method = noInstall{f.method, t}
				f.updater.Running = "0.30.0"
				f.updater.Source = fakeSource{latest: "v0.30.0"}
				f.updater.Health = func(_ context.Context, version string) error {
					if version != "0.30.0" {
						return errors.New("0.30.0 is installed")
					}
					return nil
				}
				if !update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) {
					continue
				}
				runs := update.CheckState(f.updater.Product, f.dataDir) == nil
				if runs {
					whole++
					writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved by the later release")
				} else {
					mixed++
				}
				mark, _ := os.ReadFile(filepath.Join(f.dataDir, update.LiveName))
				older := runs && strings.Contains(string(mark), "older")
				_, err := f.updater.Run(t.Context())
				if !errors.Is(err, update.ErrSuperseded) || !strings.Contains(err.Error(), "0.30.0") {
					t.Errorf("Run = %v, want the later release kept", err)
				} else if older && f.keptData("widget.db") == "" {
					t.Errorf("the newer data is not kept; Run = %v", err)
				}
				if older {
					onOlder++
				}
				got := f.read(t, "widget.db")
				if runs && got != "saved by the later release" || !runs && got != "migrated" && got != "results" {
					t.Errorf("the service could start: %v; widget.db = %q", runs, got)
				}
				if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
					t.Error(err)
				}
				if update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) {
					t.Error("it is still unfinished")
				}
				if t.Failed() {
					t.Fatalf("cut after step %d; calls %v", steps, f.method.calls)
				}
			}
			if whole == 0 || mixed == 0 && strings.Contains(name, "no exchange") {
				t.Fatalf("%d cuts left whole state and %d mixed: the test is not cutting where it thinks", whole, mixed)
			}
			if onOlder == 0 && strings.HasPrefix(name, "rollback") {
				t.Error("no cut left the older data live")
			}
		})
	}
}

func askedToRollBack(t *testing.T) *fixture {
	t.Helper()
	f := keeping(t)
	requestRollback(t, f.dataDir)
	return f
}

func failingUpdate(t *testing.T) *fixture {
	t.Helper()
	f := beforeUpdate(t)
	f.healthy = func(version string) bool { return version != "0.29.0" }
	return f
}

// The undoing of an update goes on when it could not keep the newer state. The
// hook is then told so, also by the run that settles it under a later release.
func TestALaterReleaseWithoutTheNewerStateTellsTheHook(t *testing.T) {
	for steps := 1; ; steps++ {
		f := failingUpdate(t)
		update.SetNoExchange(f.updater)
		f.updater.AfterRestore = func(context.Context, string, string) error { return nil }
		count := 0
		if !cutAt(t, f.updater, func() {
			if count++; count == steps {
				panic(powerCut{})
			}
		}) {
			t.Fatal("no cut left the state mixed")
		}
		if _, err := os.Lstat(filepath.Join(f.dataDir, update.MixedName)); err != nil {
			continue // CheckState refuses earlier: once the updater has taken the mark
		}
		kept, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "current"))
		if err != nil || len(kept) != 1 {
			t.Fatalf("the newer state is kept in %v, %v", kept, err)
		}
		if err = os.RemoveAll(kept[0]); err != nil {
			t.Fatal(err)
		}
		var given []string
		f.updater.AfterRestore = func(_ context.Context, newer, _ string) error {
			given = append(given, newer)
			return nil
		}
		f.updater.Running, f.updater.Method = "0.30.0", noInstall{f.method, t}
		f.updater.Health = func(context.Context, string) error { return nil }
		if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) {
			t.Errorf("Run = %v, want the later release kept", err)
		}
		if !slices.Equal(given, []string{""}) {
			t.Errorf("the hook was given %q, want to be told once that there is no newer state", given)
		}
		return
	}
}

// What is left of the attempt is found again by the next run, so this one has not
// succeeded. The next one leaves the state alone: the service has run on it since.
func TestALaterReleaseThatCannotClearTheRollbackAwayFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory its owner may not write to")
	}
	for steps := 1; ; steps++ {
		f := askedToRollBack(t)
		update.SetNoExchange(f.updater)
		count := 0
		if !cutAt(t, f.updater, func() {
			if count++; count == steps {
				panic(powerCut{})
			}
		}) {
			t.Fatal("no cut left the state mixed")
		}
		if update.CheckState(f.updater.Product, f.dataDir) == nil {
			continue
		}
		f.updater.Running, f.updater.Method = "0.30.0", noInstall{f.method, t}
		f.updater.Health = func(context.Context, string) error { return chmod(rollbackDir(f), 0o500) }
		_, err := f.updater.Run(t.Context())
		if chmodErr := chmod(rollbackDir(f), 0o700); chmodErr != nil {
			t.Fatal(chmodErr)
		}
		if err == nil || errors.Is(err, update.ErrSuperseded) || !strings.Contains(err.Error(), rollbackDir(f)) || !pointExists(f) {
			t.Errorf("Run = %v, the point is there: %v; want the failure, with the folder", err, pointExists(f))
		}
		if err = update.CheckState(f.updater.Product, f.dataDir); err != nil {
			t.Errorf("the state was not put right: %v", err)
		}

		writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved since")
		f.method.calls = nil
		f.updater.Health = func(context.Context, string) error { return nil }
		if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) || pointExists(f) {
			t.Errorf("the next run = %v, the point is there: %v; want it over", err, pointExists(f))
		}
		if got := f.read(t, "widget.db"); got != "saved since" || slices.Contains(f.method.calls, "stop") {
			t.Errorf("the next run did %v and left widget.db as %q; want neither touched", f.method.calls, got)
		}
		return
	}
}

// A release that is up but slow to answer is in order. It must not be stopped
// before its time is over.
func TestASlowReleaseIsNotStoppedWhenItsUpdateIsSettled(t *testing.T) {
	for name, tc := range map[string]struct {
		answersAfter time.Duration
		stops        int
	}{
		"slow":            {answersAfter: 50 * time.Second},
		"needs a restart": {answersAfter: 90 * time.Second, stops: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			if !cutAt(t, f.updater, f.onceInstalling) {
				t.Fatal("the update was not cut short")
			}
			synctest.Test(t, func(t *testing.T) {
				since := time.Now()
				f.method.calls = nil
				f.updater.Running, f.updater.HealthTimeout = "0.30.0", time.Minute
				f.updater.Health = func(context.Context, string) error {
					if time.Since(since) < tc.answersAfter {
						return errors.New("still busy")
					}
					return nil
				}
				if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) {
					t.Errorf("Run = %v, want the later release kept", err)
				}
				stops := 0
				for _, call := range f.method.calls {
					if call == "stop" {
						stops++
					}
				}
				if stops != tc.stops {
					t.Errorf("it was stopped %d times (%v), want %d", stops, f.method.calls, tc.stops)
				}
			})
		})
	}
}

func chmod(path string, perm fs.FileMode) error { return os.Chmod(path, perm) }
