// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// failingRollback is a fixture whose rollback to 0.28.0 fails: that release
// comes up, revokes an account and is then found unhealthy.
func failingRollback(t *testing.T) *fixture {
	t.Helper()
	f := keeping(t)
	f.healthy = func(version string) bool {
		if version == "0.28.0" {
			writeFile(t, filepath.Join(f.dataDir, "auth", "account"), "revoked")
		}
		return version != "0.28.0"
	}
	f.updater.BeforeForward = func(_ context.Context, older, restored, prepared string) error {
		read := func(dir string) string {
			b, err := os.ReadFile(filepath.Join(dir, "auth", "account"))
			if err != nil {
				t.Error(err)
			}
			return string(b)
		}
		if got := read(restored); got != "old" {
			t.Errorf("restored holds the account %q, want the saved copy", got)
		}
		if got := read(prepared); got != "new" {
			t.Errorf("prepared holds the account %q, want the newer state", got)
		}
		if older != f.dataDir || prepared == f.dataDir {
			t.Errorf("older is %s and prepared %s", older, prepared)
		}
		if read(older) == "revoked" {
			writeFile(t, filepath.Join(prepared, "carried"), "revoked")
		}
		return nil
	}
	requestRollback(t, f.dataDir)
	return f
}

func has(dataDir, name string) bool {
	_, err := os.Lstat(filepath.Join(dataDir, name))
	return err == nil
}

// TestBeforeForwardSurvivesACut cuts a failing rollback off after every step.
// What was changed on the older release is in the newer state at the end, and
// so is what the newer release saved if the cut came after it was back.
func TestBeforeForwardSurvivesACut(t *testing.T) {
	for name, slower := range map[string]func(*update.Updater){
		"swapped": func(*update.Updater) {}, "one by one": update.SetOneByOne, "no exchange": update.SetNoExchange,
	} {
		t.Run(name, func(t *testing.T) {
			sameOnWindows(t)
			t.Parallel()
			steps, forwarded := 1, 0
			for ; ; steps++ {
				f := failingRollback(t)
				slower(f.updater)
				count := 0
				stepped := steppedMethod{fakeMethod: f.method}
				stepped.step = func() {
					if count++; count == steps {
						panic(powerCut{})
					}
				}
				f.updater.Method = stepped
				cut := cutAt(t, f.updater, stepped.step)
				f.updater.Method = f.method
				if !cut {
					break
				}
				f.updater.Running = afterCut(f, "0.29.0")
				saved := f.updater.Running == "0.29.0" && has(f.dataDir, "carried") &&
					update.CheckState(f.updater.Product, f.dataDir) == nil
				if saved {
					forwarded++
					writeFile(t, filepath.Join(f.dataDir, "saved"), "since")
				}
				over := !pointExists(f)
				_, _ = f.updater.Run(t.Context())
				assertForwarded(t, f, saved)
				// Cut off with only its mark left to remove, a rollback leaves that
				// to the next one.
				if pointExists(f) || !over && has(f.dataDir, update.LiveName) {
					t.Error("the rollback is over and left its marks")
				}
				if t.Failed() {
					t.Fatalf("cut after step %d; calls %v", steps, f.method.calls)
				}
			}
			if steps < 20 || forwarded == 0 {
				t.Fatalf("%d steps, %d with the newer release back: the test is not cutting where it thinks", steps, forwarded)
			}
		})
	}
}

func assertForwarded(t *testing.T, f *fixture, saved bool) {
	t.Helper()
	if got := f.read(t, filepath.Join("auth", "account")); got != "new" {
		t.Errorf("the account is %q, want the newer state's", got)
	}
	if !has(f.dataDir, "carried") {
		t.Error("the change made on the older release is lost")
	}
	if saved && !has(f.dataDir, "saved") {
		t.Error("what the newer release saved after the cut is lost")
	}
}

func TestBeforeForwardFailingKeepsTheNewerState(t *testing.T) {
	f := failingRollback(t)
	f.updater.BeforeForward = func(_ context.Context, _, _, prepared string) error {
		writeFile(t, filepath.Join(prepared, "auth", "account"), "half changed")
		return errors.New("the hook failed")
	}
	if _, err := f.updater.Run(t.Context()); err == nil {
		t.Fatal("a rollback to a release that is not healthy succeeded")
	}
	if got := f.read(t, filepath.Join("auth", "account")); got != "new" || f.read(t, "installed") != "v0.29.0" {
		t.Errorf("the account is %q on %s, want the newer state untouched", got, f.read(t, "installed"))
	}
}

// The older state never went live, so there is nothing to carry over, whatever
// an earlier rollback left behind.
func TestBeforeForwardIsNotCalledWithoutAnOlderState(t *testing.T) {
	f := failingRollback(t)
	writeFile(t, filepath.Join(f.dataDir, update.LiveName), `{"state":"older"}`)
	f.updater.AfterRestore = func(context.Context, string, string) error { return errors.New("no") }
	f.updater.BeforeForward = func(context.Context, string, string, string) error {
		t.Error("the hook ran, and the older state never went live")
		return nil
	}
	if _, err := f.updater.Run(t.Context()); err == nil {
		t.Fatal("the rollback succeeded without its hook")
	}
	if got := f.read(t, filepath.Join("auth", "account")); got != "new" {
		t.Errorf("the account is %q", got)
	}
}
