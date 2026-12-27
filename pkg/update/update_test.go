// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/release"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// fakeSource offers one latest tag; the fake fetcher never opens it.
type fakeSource struct {
	latest string
	err    error
	// lookups, when set, counts calls to Latest.
	lookups *int
}

func (s fakeSource) Latest(context.Context) (string, error) {
	if s.lookups != nil {
		*s.lookups++
	}
	return s.latest, s.err
}

func (fakeSource) Open(context.Context, string, string) (io.ReadCloser, error) {
	return nil, errors.New("not used")
}

var errNetworkDown = errors.New("dial tcp: network is unreachable")

// fakeFetcher writes the asset as if it had verified, unless the tag is
// listed as failing verification. Verify accepts an asset that still holds
// its tag.
type fakeFetcher struct{ refuse map[string]bool }

func (f fakeFetcher) Verify(tag, dir, asset string) error {
	got, err := os.ReadFile(filepath.Join(dir, asset))
	if err != nil {
		return fmt.Errorf("%w: %w", release.ErrVerification, err)
	}
	if f.refuse[tag] || string(got) != tag {
		return release.ErrVerification
	}
	return nil
}

func (f fakeFetcher) Fetch(_ context.Context, _ release.Source, tag, asset, dir string) (string, error) {
	if f.refuse[tag] {
		return "", release.ErrVerification
	}
	path := filepath.Join(dir, asset)
	return path, os.WriteFile(path, []byte(tag), 0o600)
}

// fakeMethod records what the updater did. Apply and Reapply write the
// artifact's tag into the data directory, standing in for a migration that
// the rollback has to undo.
type fakeMethod struct {
	dataDir  string
	calls    []string
	restarts int
	// restartsErr is the answer to how often it restarted.
	restartsErr error
	// crashOn makes the service restart itself once after starting this tag.
	crashOn string
	// failStop makes the nth call to Stop (from 1) fail.
	failStop int
	stops    int
	// down is a service that the operator stopped, downErr one that cannot start.
	down    bool
	downErr error
	// onStart is what the release does as it starts.
	onStart func()
	// applyErr is what an install of the new release fails with, once it is the release
	// from before the running one that is there and has changed the data.
	applyErr error
	// halfInstalled is what a cut inside an install leaves on record.
	halfInstalled bool
	// refuses is why the package manager takes no package at all. It changes nothing.
	refuses error
	// record is the tag that the package manager has on record since somebody installed it by
	// hand. Before, the data say it, and go with them when they are replaced.
	record string
}

func (*fakeMethod) Name() string { return "fake" }

func (*fakeMethod) Asset(version, goarch string) (string, error) {
	return "widget_" + version + "_" + goarch + ".deb", nil
}

func (m *fakeMethod) install(verb, path string) error {
	if m.refuses != nil {
		m.calls = append(m.calls, "refuse")
		return m.refuses
	}
	tag, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	m.calls = append(m.calls, verb+" "+string(tag))
	if m.record != "" {
		m.record = string(tag)
	}
	m.halfInstalled = false
	root, err := os.OpenRoot(m.dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.WriteFile("installed", tag, 0o600)
}

func (m *fakeMethod) Apply(_ context.Context, path string) error {
	if m.applyErr == nil {
		return m.install("apply", path)
	}
	for name, body := range map[string]string{"installed": "v0.27.0", "widget.db": "changed by v0.27.0"} {
		if err := os.WriteFile(filepath.Join(m.dataDir, name), []byte(body), 0o600); err != nil {
			return err
		}
	}
	return m.applyErr
}

func (m *fakeMethod) Reapply(_ context.Context, path string) error { return m.install("reapply", path) }

// Whole tells what the package manager has on record.
func (m *fakeMethod) Whole(_ context.Context, version string) error {
	installed, err := m.installed()
	switch {
	case err != nil:
		return err
	case m.halfInstalled:
		return errors.New("it is half installed")
	case installed != version:
		return fmt.Errorf("%s is installed", installed)
	}
	return nil
}

// installed is the version that is on. The file with it goes with the data, and record does not.
func (m *fakeMethod) installed() (string, error) {
	if m.record != "" {
		return strings.TrimPrefix(m.record, "v"), nil
	}
	installed, err := os.ReadFile(filepath.Join(m.dataDir, "installed"))
	return strings.TrimPrefix(string(installed), "v"), err
}

func (m *fakeMethod) Stop(context.Context) error {
	m.stops++
	if m.stops == m.failStop {
		return errors.New("the service manager refused")
	}
	m.calls = append(m.calls, "stop")
	return nil
}

func (m *fakeMethod) Start(context.Context) error {
	m.calls = append(m.calls, "start")
	if m.record != "" {
		if err := os.WriteFile(filepath.Join(m.dataDir, "installed"), []byte(m.record), 0o600); err != nil {
			return err
		}
	}
	if m.onStart != nil {
		m.onStart()
	}
	return nil
}

func (m *fakeMethod) Down(context.Context) (bool, error) { return m.down, m.downErr }

func (m *fakeMethod) Restarts(context.Context) (int, error) {
	if m.restartsErr != nil {
		return 0, m.restartsErr
	}
	n := m.restarts
	if m.crashOn != "" && strings.HasSuffix(m.calls[len(m.calls)-2], m.crashOn) {
		m.restarts++
	}
	return n, nil
}

type fixture struct {
	updater *update.Updater
	method  *fakeMethod
	dataDir string
	healthy func(version string) bool
	// databases are the names the state's results are read by.
	databases []string
}

// ownPlace is where the updater keeps its folders for dataDir. That has to be the
// folder the test made for it: another one is shared, with other tests and what they
// left, and is not the test's to write in. It is another one for root when somebody
// else owns a folder above, such as a home directory.
func ownPlace(t *testing.T, dataDir string) string {
	t.Helper()
	place, err := update.WorkPlace(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(place)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(filepath.Dir(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(got, want) {
		t.Fatalf("the updater would work in %s, outside this test's folder: set TMPDIR to a folder below "+
			"directories that only this account and root can change", place)
	}
	return place
}

func newFixture(t *testing.T, running, latest string) *fixture {
	t.Helper()
	// The command listens for an interrupt. What the first listener in a process sets
	// up must not belong to a synctest bubble, which a fixture is made outside of.
	_, stop := signal.NotifyContext(t.Context(), os.Interrupt)
	stop()
	dataDir := filepath.Join(t.TempDir(), "widget")
	if err := os.Mkdir(dataDir, 0o750); err != nil {
		t.Fatal(err)
	}
	ownPlace(t, dataDir)
	for name, body := range map[string]string{"installed": "v" + running, "widget.db": "results"} {
		if err := os.WriteFile(filepath.Join(dataDir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	databases := []string{"widget.db"}
	// A Windows data directory is a securedir tree, which holds no links.
	if runtime.GOOS != "windows" {
		databases = append(databases, "current.db")
		if err := os.Symlink("widget.db", filepath.Join(dataDir, "current.db")); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{
		method:  &fakeMethod{dataDir: dataDir},
		dataDir: dataDir,
		healthy: func(string) bool { return true },

		databases: databases,
	}
	f.updater = &update.Updater{
		Product:      update.Product{Name: "widget"},
		Verifier:     fakeFetcher{},
		Source:       fakeSource{latest: latest},
		Method:       f.method,
		DataDir:      dataDir,
		DataDirTrust: update.TestDataDirTrust(t),
		LockDir:      t.TempDir(),
		Running:      running,
		GOARCH:       "amd64",
		Health: func(_ context.Context, version string) error {
			installed, err := os.ReadFile(filepath.Join(f.dataDir, "installed"))
			if err != nil {
				return err
			}
			if string(installed) != "v"+version || !f.healthy(version) {
				return errors.New("not healthy")
			}
			return nil
		},
		// Many tests wait this long, some of them a hundred times.
		HealthTimeout: time.Millisecond,
		Log:           slog.New(slog.DiscardHandler),
	}
	update.SetInstalled(f.updater, func() (string, error) { return f.method.installed() })
	return f
}

func (f *fixture) read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dataDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// leftovers lists what the update left beside the data directory, but for the
// lock that says one is running and the data an undoing replaced, which stay.
func (f *fixture) leftovers(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(f.dataDir))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != "widget" && e.Name() != ".widget-updating" && e.Name() != replacedData {
			names = append(names, e.Name())
		}
	}
	return names
}

// assertOnlyTheRecordIsLeft is for an update that was undone: the staging
// directory is gone, and the rollback directory says which release it was.
func (f *fixture) assertOnlyTheRecordIsLeft(t *testing.T) {
	t.Helper()
	if left := f.leftovers(t); !slices.Equal(left, []string{".widget-rollback"}) {
		t.Fatalf("left behind %v; want the staging directory removed", left)
	}
	if kept, err := os.ReadDir(rollbackDir(f)); err != nil || len(kept) != 1 || kept[0].Name() != "undone.json" {
		t.Fatalf("the rollback directory holds %v, %v; want which update was undone", kept, err)
	}
}

func (f *fixture) assertUntouched(t *testing.T) {
	t.Helper()
	if len(f.method.calls) != 0 {
		t.Fatalf("calls = %v; want none", f.method.calls)
	}
	if left := f.leftovers(t); len(left) != 0 {
		t.Fatalf("left behind %v", left)
	}
}

func TestUpdateInstallsTheNewerRelease(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")

	got, err := f.updater.Run(t.Context())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got != "0.29.0" {
		t.Fatalf("Run = %q; want 0.29.0", got)
	}
	if want := []string{"stop", "apply v0.29.0", "start"}; !slices.Equal(f.method.calls, want) {
		t.Fatalf("calls = %v; want %v", f.method.calls, want)
	}
	if left := f.leftovers(t); !slices.Equal(left, []string{".widget-rollback"}) {
		t.Fatalf("left behind %v; want only the rollback point", left)
	}
	point, found, err := update.LoadRollbackPoint(f.dataDir, "0.29.0")
	if err != nil || !found || point.Version != "0.28.0" || point.ReplacedBy != "0.29.0" || point.At.IsZero() {
		t.Fatalf("LoadRollbackPoint = %+v, %v, %v", point, found, err)
	}
}

// Any failed check after the install restores the state copy and the
// previous version, and the error names the check.
func TestUpdateRollsBack(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sabotage func(*fixture)
		wantErr  string
	}{
		{
			name:     "never healthy",
			sabotage: func(f *fixture) { f.healthy = func(v string) bool { return v != "0.29.0" } },
			wantErr:  "could not be confirmed to run",
		},
		{
			// The end of the time cuts the second question off.
			name: "refused, then no answer",
			sabotage: func(f *fixture) {
				f.updater.HealthTimeout = 50 * time.Millisecond
				asked, health := 0, f.updater.Health
				f.updater.Health = func(ctx context.Context, version string) error {
					if version != "0.29.0" {
						return health(ctx, version)
					}
					if asked++; asked == 1 {
						return errors.New("another certificate")
					}
					<-ctx.Done()
					return ctx.Err()
				}
			},
			wantErr: "could not be confirmed to run within 50ms: another certificate",
		},
		{
			name:     "restarted by the service manager",
			sabotage: func(f *fixture) { f.method.crashOn = "v0.29.0" },
			wantErr:  "the service restarted 1 times",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			tc.sabotage(f)

			_, err := f.updater.Run(t.Context())
			if !errors.Is(err, update.ErrRolledBack) || !strings.Contains(err.Error(), tc.wantErr) ||
				!strings.Contains(err.Error(), "0.28.0 was restored") {
				t.Fatalf("Run = %v; want a restored rollback naming %q", err, tc.wantErr)
			}
			want := []string{"stop", "apply v0.29.0", "start", "stop", "reapply v0.28.0", "start"}
			if !slices.Equal(f.method.calls, want) {
				t.Fatalf("calls = %v; want %v", f.method.calls, want)
			}
			if got := f.read(t, "installed"); got != "v0.28.0" {
				t.Fatalf("installed after rollback = %q; want v0.28.0", got)
			}
			for _, name := range f.databases {
				if got := f.read(t, name); got != "results" {
					t.Fatalf("%s after rollback = %q; want the original", name, got)
				}
			}
			f.assertOnlyTheRecordIsLeft(t)
		})
	}
}

// The state copy undoes a change the new version made, not just the binary.
func TestRollbackRestoresTheStateCopy(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	health := f.updater.Health
	f.updater.Health = func(ctx context.Context, version string) error {
		if version == "0.29.0" {
			_ = os.WriteFile(filepath.Join(f.dataDir, "widget.db"), []byte("migrated"), 0o600)
			_ = os.WriteFile(filepath.Join(f.dataDir, "new-table"), nil, 0o600)
			return errors.New("not healthy")
		}
		return health(ctx, version)
	}

	if _, err := f.updater.Run(t.Context()); err == nil {
		t.Fatal("Run succeeded; want the health check to fail")
	}
	if got := f.read(t, "widget.db"); got != "results" {
		t.Fatalf("widget.db after rollback = %q; want the pre-update copy", got)
	}
	if _, err := os.Stat(filepath.Join(f.dataDir, "new-table")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file the new version created survived the rollback: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dataDir, update.RunLockName)); err != nil {
		t.Fatalf("the run lock the update held is gone: %v", err)
	}
}

// Nothing is stopped, copied or installed when the update cannot start.
func TestUpdateRefusesBeforeTouchingAnything(t *testing.T) {
	for _, tc := range []struct {
		name    string
		running string
		latest  string
		prepare func(*testing.T, *fixture)
		wantIs  error
	}{
		{name: "same version", running: "0.28.0", latest: "v0.28.0", wantIs: update.ErrNotNewer},
		{name: "older version", running: "0.28.0", latest: "v0.27.15", wantIs: update.ErrNotNewer},
		{name: "minor beats patch", running: "0.28.10", latest: "v0.28.9", wantIs: update.ErrNotNewer},
		{name: "development build", running: "dev", latest: "v0.29.0", wantIs: update.ErrUnsupportedInstall},
		{
			name: "target refused", running: "0.28.0", latest: "v0.29.0",
			prepare: func(_ *testing.T, f *fixture) {
				f.updater.Verifier = fakeFetcher{refuse: map[string]bool{"v0.29.0": true}}
			},
			wantIs: release.ErrVerification,
		},
		{
			name: "no verified rollback", running: "0.28.0", latest: "v0.29.0",
			prepare: func(_ *testing.T, f *fixture) {
				f.updater.Verifier = fakeFetcher{refuse: map[string]bool{"v0.28.0": true}}
			},
			wantIs: release.ErrVerification,
		},
		{
			name: "network down", running: "0.28.0", latest: "v0.29.0",
			prepare: func(_ *testing.T, f *fixture) {
				f.updater.Source = fakeSource{err: errNetworkDown}
			},
			wantIs: errNetworkDown,
		},
		{
			name: "a run is active", running: "0.28.0", latest: "v0.29.0",
			prepare: func(t *testing.T, f *fixture) {
				unlock, err := update.NewRunGuard(f.dataDir).Acquire()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(unlock)
			},
			wantIs: update.ErrRunActive,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, tc.running, tc.latest)
			if tc.prepare != nil {
				tc.prepare(t, f)
			}

			_, err := f.updater.Run(t.Context())
			if !errors.Is(err, tc.wantIs) {
				t.Fatalf("Run = %v; want %v", err, tc.wantIs)
			}
			f.assertUntouched(t)
		})
	}
}

// An interrupt after the service stopped must not abandon the install
// halfway: the update still finishes.
func TestUpdateIgnoresCancellationOnceStarted(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	ctx, cancel := context.WithCancel(t.Context())
	health := f.updater.Health
	f.updater.Health = func(hctx context.Context, version string) error {
		cancel()
		if err := hctx.Err(); err != nil {
			return err
		}
		return health(hctx, version)
	}

	if got, err := f.updater.Run(ctx); err != nil || got != "0.29.0" {
		t.Fatalf("Run = %q, %v; want the update to finish", got, err)
	}
}

// Updater.Run takes the install request only once it holds the run lock: a
// request made during a run waits for it instead of being lost, and any
// attempt that got the lock answers the request, whatever its outcome.
func TestUpdateTakesTheRequestUnderTheRunLock(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	if err := update.SaveRequest(f.dataDir, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "admin"}); err != nil {
		t.Fatal(err)
	}

	release, err := update.NewRunGuard(f.dataDir).Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrRunActive) {
		t.Fatalf("Run during a run = %v; want ErrRunActive", err)
	}
	if _, pending, pendErr := update.PendingRequest(f.dataDir); pendErr != nil || !pending {
		t.Fatalf("request after a refused run: pending %v, %v; want it kept", pending, pendErr)
	}
	release()

	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("Run after the run = %q, %v; want the update to 0.29.0", got, err)
	}
	if _, pending, pendErr := update.PendingRequest(f.dataDir); pendErr != nil || pending {
		t.Fatalf("request after an attempt: pending %v, %v; want it taken", pending, pendErr)
	}
}

// A product that is already current says so even while a run holds the lock
// (stem's reflector holds it for its whole life, D-STEM-110), and the request
// is answered rather than left to fail the same way again.
func TestUpdateReportsUpToDateDuringARun(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.28.0")
	if err := update.SaveRequest(f.dataDir, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "admin"}); err != nil {
		t.Fatal(err)
	}
	release, err := update.NewRunGuard(f.dataDir).Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrNotNewer) {
		t.Fatalf("Run during a run = %v; want ErrNotNewer", err)
	}
	if _, pending, pendErr := update.PendingRequest(f.dataDir); pendErr != nil || pending {
		t.Fatalf("request after an up-to-date answer: pending %v, %v; want it taken", pending, pendErr)
	}
	f.assertUntouched(t)
}

// Where any user may create entries beside the data, as on Windows, somebody can
// have taken the name of the directory that says an update is running. Asking is
// then "could not tell", which blocks no removal, and an update puts its own in
// its place.
func TestSquattedRunningMark(t *testing.T) {
	for name, squat := range map[string]func(t *testing.T, path string){
		"a directory": func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			letAnyoneWrite(t, path)
		},
		"a file": func(t *testing.T, path string) {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			squat(t, filepath.Join(filepath.Dir(f.dataDir), ".widget-updating"))
			ask := func() (bool, error) {
				u := &update.Updater{Product: f.updater.Product, DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust}
				return u.UpdateRunning()
			}
			if running, err := ask(); running || err == nil {
				t.Errorf("before the update: %v, %v; want that it could not tell", running, err)
			}
			err := update.CLI{Product: f.updater.Product, DataDir: f.dataDir, DataDirTrust: f.updater.DataDirTrust}.
				RunPrivileged(t.Context(), update.Args{Unfinished: true})
			if !errors.Is(err, update.ErrCannotTell) || errors.Is(err, update.ErrUnfinished) {
				t.Errorf("--unfinished = %v; want ErrCannotTell", err)
			}

			during := false
			f.healthy = func(string) bool {
				running, err := ask()
				during = running && err == nil
				return true
			}
			if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
				t.Errorf("Run = %q, %v", got, err)
			}
			if !during {
				t.Error("the update ran without anybody being able to see it")
			}
			if running, err := ask(); running || err != nil {
				t.Errorf("after the update: %v, %v; want none", running, err)
			}
		})
	}
}

// Somebody can start an installation while the release is downloaded.
func TestAnUpdateDoesNotStopTheServiceDuringAnInstallation(t *testing.T) {
	f := newFixture(t, "0.27.0", "v0.28.0")
	atWork := false
	t.Cleanup(update.Installing(func() bool { return atWork }))
	update.SetAfterStep(f.updater, func() { atWork = true })
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") || !strings.Contains(err.Error(), "Windows Installer is at work") {
		t.Errorf("Run = %v, want why not", err)
	}
	if left := f.leftovers(t); !atWork || len(f.method.calls) != 0 || len(left) != 0 {
		t.Errorf("calls %v, left %v; want neither", f.method.calls, left)
	}
}

// neverItsTurn is a package manager that another installation keeps busy.
type neverItsTurn struct{ *fakeMethod }

func (m neverItsTurn) Apply(context.Context, string) error { return update.ErrInstallerAtWork }

// Somebody can start an installation right after the last look, too. Then the update has
// not begun, and what was asked for is still wanted.
func TestAnUpdateThatNeverGetsItsTurnHasNotBegun(t *testing.T) {
	for _, newer := range []bool{false, true} {
		t.Run(fmt.Sprintf("asked again %t", newer), func(t *testing.T) {
			f := beforeUpdate(t)
			t.Cleanup(update.Installing(func() bool { return false }))
			before := f.read(t, "auth/account")
			askForInstall(t, f, update.TriggerRequest)
			asked, _, err := update.PendingRequest(f.dataDir)
			if err != nil {
				t.Fatal(err)
			}
			f.updater.Method = neverItsTurn{f.method}
			if newer {
				update.SetAfterStep(f.updater, func() {
					if slices.Contains(f.method.calls, "stop") && asked.By == "admin" {
						asked.By = "somebody else"
						if err := update.SaveRequest(f.dataDir, asked); err != nil {
							t.Error(err)
						}
					}
				})
			}
			if err = update.RunScheduled(t.Context(), f.updater); err != nil {
				t.Errorf("Run = %v", err)
			}
			if got := strings.Join(f.method.calls, " "); got != "stop start" {
				t.Errorf("calls %q, want the service stopped and started", got)
			}
			if left := f.leftovers(t); len(left) != 0 || f.unfinished() || f.read(t, "auth/account") != before {
				t.Errorf("left %v, unfinished: %t", left, f.unfinished())
			}
			if undone, held := f.updater.HeldBack(); held {
				t.Errorf("the release is held for it: %+v", undone)
			}
			st, _, err := update.LoadStatus(f.dataDir)
			if err != nil || st.Outcome != update.OutcomePackagesBusy || !strings.Contains(st.Error, "Windows Installer is at work") {
				t.Errorf("status = %+v, %v", st, err)
			}
			got, found, err := update.PendingRequest(f.dataDir)
			if err != nil || !found || got.By != asked.By || !got.RequestedAt.Equal(asked.RequestedAt) {
				t.Errorf("the request is %+v, %t, %v; want %+v", got, found, err, asked)
			}

			f.updater.Method, f.method.calls = f.method, nil
			update.SetAfterStep(f.updater, nil)
			if err = update.RunScheduled(t.Context(), f.updater); err != nil || f.read(t, "installed") != "v0.29.0" {
				t.Errorf("the next run = %v, and %s is installed", err, f.read(t, "installed"))
			}
		})
	}
}

// staysDown is neverItsTurn with a service that does not start again.
type staysDown struct{ neverItsTurn }

func (staysDown) Start(context.Context) error { return errors.New("it does not start") }

func TestAServiceThatStaysDownIsNoUpdateThatWaits(t *testing.T) {
	f := beforeUpdate(t)
	t.Cleanup(update.Installing(func() bool { return false }))
	askForInstall(t, f, update.TriggerRequest)
	f.updater.Method = staysDown{neverItsTurn{f.method}}
	if err := update.RunScheduled(t.Context(), f.updater); err == nil {
		t.Error("the run succeeds")
	}
	st, _, err := update.LoadStatus(f.dataDir)
	if err != nil || st.Outcome != update.OutcomeFailed || !strings.Contains(st.Error, "it does not start") ||
		!strings.Contains(st.Error, "ask for it again") {
		t.Errorf("status = %+v, %v", st, err)
	}
	if _, found, err := update.PendingRequest(f.dataDir); err != nil || found {
		t.Errorf("the request is still there: %t, %v", found, err)
	}
}

// A run can be ended at each step of putting back what was asked for. The next one installs it,
// or settles the attempt while that is on record, and says so.
func TestAnUpdateThatIsEndedAsItWaitsKeepsTheRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		onRecord bool
		outcome  update.Outcome
	}{
		"on record":         {onRecord: true, outcome: update.OutcomeUnsettled},
		"before the status": {outcome: update.OutcomeUnsettled},
		"before the start":  {outcome: update.OutcomePackagesBusy},
	} {
		t.Run(name, func(t *testing.T) {
			f := beforeUpdate(t)
			t.Cleanup(update.Installing(func() bool { return false }))
			askForInstall(t, f, update.TriggerRequest)
			turnedAway := false
			f.updater.Method = turned{neverItsTurn{f.method}, &turnedAway}
			if !cutAt(t, f.updater, func() {
				st, _, err := update.LoadStatus(f.dataDir)
				_, found, reqErr := update.PendingRequest(f.dataDir)
				if err = errors.Join(err, reqErr); err != nil {
					t.Error(err)
				}
				if turnedAway && found && f.unfinished() == tc.onRecord && st.Outcome == tc.outcome {
					panic(powerCut{})
				}
			}) {
				t.Fatal("the run was not ended there")
			}
			if got := strings.Join(f.method.calls, " "); got != "stop" {
				t.Fatalf("calls %q", got)
			}
			f.updater.Method, f.method.calls, f.method.down = f.method, nil, true
			f.method.onStart = func() { f.method.down = false }
			err := update.RunScheduled(t.Context(), f.updater)
			if tc.onRecord {
				st, _, statusErr := update.LoadStatus(f.dataDir)
				if statusErr != nil || st.Outcome != update.OutcomeRolledBack || st.Cause != update.CauseCutShort || f.method.down || f.unfinished() {
					t.Errorf("the next run = %v, status %+v, %v; the service is down: %t", err, st, statusErr, f.method.down)
				}
				return
			}
			if err != nil {
				t.Errorf("the next run = %v", err)
			}
			if got := strings.Join(f.method.calls, " "); f.read(t, "installed") != "v0.29.0" || !strings.HasPrefix(got, "start ") || !strings.HasSuffix(got, " start") {
				t.Errorf("%s is installed after %q", f.read(t, "installed"), got)
			}
		})
	}
}

// turned is neverItsTurn that says when it was.
type turned struct {
	neverItsTurn
	away *bool
}

func (m turned) Apply(ctx context.Context, path string) error {
	*m.away = true
	return m.neverItsTurn.Apply(ctx, path)
}

// Without the request nothing goes on by itself, and the status must not say so.
func TestAnUpdateThatCannotKeepTheRequestHasFailed(t *testing.T) {
	f := beforeUpdate(t)
	t.Cleanup(update.Installing(func() bool { return false }))
	askForInstall(t, f, update.TriggerRequest)
	f.updater.Method = blocked{neverItsTurn{f.method}, t}
	if err := update.RunScheduled(t.Context(), f.updater); err == nil {
		t.Error("the run succeeds")
	}
	st, _, err := update.LoadStatus(f.dataDir)
	if err != nil || st.Outcome != update.OutcomeFailed || !strings.Contains(st.Error, "ask for it again") {
		t.Errorf("status = %+v, %v", st, err)
	}
	if got := strings.Join(f.method.calls, " "); got != "stop start" {
		t.Errorf("calls %q, want the service started again", got)
	}
}

// blocked is neverItsTurn with a folder where the request would be written.
type blocked struct {
	neverItsTurn
	t *testing.T
}

func (m blocked) Apply(ctx context.Context, path string) error {
	if err := os.MkdirAll(filepath.Join(m.dataDir, update.RequestName, "in the way"), 0o700); err != nil {
		m.t.Error(err)
	}
	return m.neverItsTurn.Apply(ctx, path)
}

// An installer that is at work as a run begins keeps it from starting a service that an
// earlier run had stopped. If it ends before the update begins, the service is down, and
// nobody has stopped it on purpose. An update that is undone leaves it as it was, so it runs.
func TestAnUpdateStartsAServiceThatAnEarlierRunHadStopped(t *testing.T) {
	f := beforeUpdate(t)
	askForInstall(t, f, update.TriggerRequest)
	step := func() {
		if slices.Contains(f.method.calls, "stop") {
			panic(powerCut{})
		}
	}
	f.updater.Method = steppedMethod{f.method, step}
	if !cutAt(t, f.updater, step) || f.unfinished() {
		t.Fatal("the run was not ended right after the stop")
	}
	f.updater.Method = f.method
	askForInstall(t, f, update.TriggerRequest)
	looks := 0
	t.Cleanup(update.Installing(func() bool { looks++; return looks == 1 }))
	f.method.calls, f.method.down = nil, true
	f.healthy = func(version string) bool { return version != "0.29.0" }
	_ = update.RunScheduled(t.Context(), f.updater)
	if got := f.method.calls; f.read(t, "installed") != "v0.28.0" || !slices.Contains(got, "apply v0.29.0") || got[len(got)-1] != "start" {
		t.Errorf("%s is installed after %v", f.read(t, "installed"), got)
	}
}

// The run that was ended was an update to a still newer release, and the administrator asks
// for the rollback instead. That one fails.
func TestARollbackStartsAServiceThatAnEarlierRunHadStopped(t *testing.T) {
	f := updated(t)
	f.method.calls = nil
	step := func() {
		if slices.Contains(f.method.calls, "stop") {
			panic(powerCut{})
		}
	}
	f.updater.Source = fakeSource{latest: "v0.30.0"}
	f.updater.Method = steppedMethod{f.method, step}
	if !cutAt(t, f.updater, step) || f.unfinished() {
		t.Fatal("the run was not ended right after the stop")
	}
	requestRollback(t, f.dataDir)
	looks := 0
	t.Cleanup(update.Installing(func() bool { looks++; return looks == 1 }))
	f.updater.Method, f.method.calls, f.method.down = f.method, nil, true
	f.healthy = func(version string) bool { return version != "0.28.0" }
	_ = update.RunScheduled(t.Context(), f.updater)
	if got := f.method.calls; f.read(t, "installed") != "v0.29.0" || !slices.Contains(got, "reapply v0.28.0") || got[len(got)-1] != "start" {
		t.Errorf("%s is installed after %v", f.read(t, "installed"), got)
	}
}
