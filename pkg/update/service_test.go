// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"io/fs"
	"path/filepath"
	"slices"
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
			want := []string{"WIDGET_ADDR=0.0.0.0:8443", "WIDGET_KEY=secret"}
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
		if err == nil && filepath.Base(path) == "service.json" {
			t.Errorf("cut after step %d: %s was left behind", step, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
