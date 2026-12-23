// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"context"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// droppingMethod is an install whose package registers the service again, which
// drops the environment an operator gave it. One value is one process: what it
// remembers goes with it, and *live is what the host has.
type droppingMethod struct {
	steppedMethod

	live       *[]string
	remembered []string
}

func (m *droppingMethod) Stop(ctx context.Context) error {
	if m.remembered == nil {
		m.remembered = *m.live
	}
	return m.steppedMethod.Stop(ctx)
}

func (m *droppingMethod) Apply(ctx context.Context, path string) error {
	*m.live = nil
	return m.steppedMethod.Apply(ctx, path)
}

func (m *droppingMethod) Reapply(ctx context.Context, path string) error {
	*m.live = nil
	return m.steppedMethod.Reapply(ctx, path)
}

func (m *droppingMethod) Start(ctx context.Context) error {
	if len(m.remembered) > 0 {
		*m.live = m.remembered
	}
	return m.steppedMethod.Start(ctx)
}

func (m *droppingMethod) ServiceEnvironment() []string { return m.remembered }

func (m *droppingMethod) ResumeService(environment []string) {
	m.remembered = environment
	if len(*m.live) > 0 {
		m.remembered = *m.live
	}
}

// The power can fail anywhere in an update or a rollback, whether it works or
// fails. Once the next run has settled it the service has its environment, and
// no copy of it is left behind.
func TestServiceEnvironmentSurvivesACut(t *testing.T) {
	for _, tc := range []struct {
		name      string
		rollback  bool
		unhealthy string
	}{
		{name: "update"},
		{name: "update that fails", unhealthy: "0.29.0"},
		{name: "rollback", rollback: true},
		{name: "rollback that fails", rollback: true, unhealthy: "0.28.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// More than the other files the update reads may hold.
			want := []string{"WIDGET_ADDR=0.0.0.0:8443", "WIDGET_KEY=" + strings.Repeat("secret", 2000)}
			steps := 1
			for ; ; steps++ {
				f := newFixture(t, "0.28.0", "v0.29.0")
				running := "0.28.0"
				if tc.rollback {
					if _, err := f.updater.Run(t.Context()); err != nil {
						t.Fatal(err)
					}
					running = "0.29.0"
					f.updater.Running = running
					requestRollback(t, f.dataDir)
				}
				f.healthy = func(version string) bool { return version != tc.unhealthy }
				live, count := want, 0
				step := func() {
					if count++; count == steps {
						panic(powerCut{})
					}
				}
				f.updater.Method = &droppingMethod{steppedMethod: steppedMethod{f.method, step}, live: &live}
				if !cutAt(t, f.updater, step) {
					break
				}
				f.updater.Running = afterCut(f, running)
				f.updater.Source = fakeSource{latest: "v" + f.updater.Running}
				f.updater.Method = &droppingMethod{steppedMethod: steppedMethod{f.method, func() {}}, live: &live}
				_, err := f.updater.Run(t.Context())
				if !slices.Equal(live, want) {
					t.Fatalf("cut after step %d: the service has %q, want %q; settled with %v; calls %v",
						steps, live, want, err, f.method.calls)
				}
				assertNoServiceSettings(t, f, steps)
			}
			if steps < 6 {
				t.Fatalf("only %d steps: the test is not cutting where it thinks", steps)
			}
		})
	}
}

func assertNoServiceSettings(t *testing.T, f *fixture, step int) {
	t.Helper()
	err := filepath.WalkDir(filepath.Dir(f.dataDir), func(path string, _ fs.DirEntry, err error) error {
		if err == nil && filepath.Base(path) == "service.json" || err == nil && strings.HasPrefix(filepath.Base(path), ".service.json") {
			t.Errorf("cut after step %d: %s was left behind", step, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// cutInInstall is an update or, after one, a rollback whose power was lost while
// the package was going on. It returns the directory that holds the copy.
func cutInInstall(t *testing.T, f *fixture, live *[]string, rollback bool) (dir string) {
	t.Helper()
	running, install := "0.28.0", "apply"
	if rollback {
		if _, err := f.updater.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		running, install = "0.29.0", "reapply"
		f.updater.Running = running
		requestRollback(t, f.dataDir)
	}
	step := func() {
		if n := len(f.method.calls); n > 0 && strings.HasPrefix(f.method.calls[n-1], install+" ") {
			panic(powerCut{})
		}
	}
	f.updater.Method = &droppingMethod{steppedMethod: steppedMethod{f.method, step}, live: live}
	if !cutAt(t, f.updater, step) {
		t.Fatal("it was not cut short")
	}
	f.updater.Running = afterCut(f, running)
	f.updater.Source = fakeSource{latest: "v" + f.updater.Running}
	f.updater.Method = &droppingMethod{steppedMethod: steppedMethod{f.method, func() {}}, live: live}
	found, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-*", "service.json"))
	if err != nil || len(found) != 1 {
		t.Fatalf("the saved environment is at %q (%v), want one place", found, err)
	}
	return filepath.Dir(found[0])
}

// Without its copy the service is still settled and started, the operator is
// told, and no later run finds the damaged copy or part of one.
func TestADamagedServiceCopyDoesNotStopTheSettling(t *testing.T) {
	for name, rollback := range map[string]bool{"update": false, "rollback": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, live := newFixture(t, "0.28.0", "v0.29.0"), []string{"WIDGET_KEY=secret"}
			dir := cutInInstall(t, f, &live, rollback)
			writeFile(t, filepath.Join(dir, "service.json"), `{"environment":["WIDGET_KEY=sec`)
			writeFile(t, filepath.Join(dir, ".service.json.tmp-ABC"), `{"environment":["WIDGET_KEY=sec`)
			var logged bytes.Buffer
			f.updater.Log = slog.New(slog.NewTextHandler(&logged, nil))
			if _, err := f.updater.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			if last := f.method.calls[len(f.method.calls)-1]; last != "start" {
				t.Errorf("the service was left stopped: %v", f.method.calls)
			}
			if out := logged.String(); !strings.Contains(out, "update.service_environment_lost") || strings.Contains(out, "sec") {
				t.Errorf("the log does not tell of the lost environment, or holds a value:\n%s", out)
			}
			assertNoServiceSettings(t, f, 0)
		})
	}
}

// A rollback that was cut short and cannot go on yet keeps the copy: the
// package has already dropped the environment.
func TestARollbackThatCannotGoOnKeepsTheServiceCopy(t *testing.T) {
	want := []string{"WIDGET_KEY=secret"}
	f, live := newFixture(t, "0.28.0", "v0.29.0"), want
	f.healthy = func(string) bool { return true }
	cutInInstall(t, f, &live, true)
	f.updater.Running = "0.29.0" // the cut came before the program was replaced
	f.method.failStop = f.method.stops + 1
	if _, err := f.updater.Run(t.Context()); err == nil {
		t.Fatal("Run went on with a service that does not stop")
	}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(live, want) {
		t.Fatalf("the service has %q, want %q", live, want)
	}
}

// What an operator set after the cut is kept, and the log says so.
func TestAnEnvironmentSetSinceTheCutIsKept(t *testing.T) {
	f, live := newFixture(t, "0.28.0", "v0.29.0"), []string{"WIDGET_KEY=secret"}
	cutInInstall(t, f, &live, false)
	since := []string{"WIDGET_KEY=other"}
	live = since
	var logged bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&logged, nil))
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if out := logged.String(); !slices.Equal(live, since) || !strings.Contains(out, "kept=current") ||
		strings.Contains(out, "secret") || strings.Contains(out, "other") {
		t.Fatalf("the service has %q, want %q; the log:\n%s", live, since, out)
	}
}
