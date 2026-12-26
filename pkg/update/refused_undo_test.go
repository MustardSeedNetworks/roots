// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// A release that has answered stays when its data cannot be kept, and it goes on serving:
// whoever has to make room may need it.
func TestARefusedUndoLeavesTheServiceRunning(t *testing.T) {
	for name, down := range map[string]bool{"it ran before the update": false, "it was stopped before": true} {
		t.Run(name, func(t *testing.T) {
			f := stoppedFixture(t)
			f.method.down = down
			f.noCopies()
			f.healthy = func(version string) bool {
				if version == "0.29.0" {
					writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
					if err := f.answer(); err != nil {
						t.Error(err)
					}
				}
				panic(powerCut{})
			}
			if !cutOff(func() { _, _ = f.updater.Run(t.Context()) }) {
				t.Fatal("the new release was not started")
			}
			f.updater.Running = afterCut(f, "0.28.0")
			f.healthy = func(version string) bool { return version != "0.29.0" }
			f.method.calls = nil
			update.SetFreeSpace(f.updater, 1<<20)
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, false)
			if last := f.method.calls[len(f.method.calls)-1]; (last == "stop") != down {
				t.Errorf("calls = %v, was it stopped before the update: %v", f.method.calls, down)
			}
			for _, want := range []string{"free at least", "The undoing waits for that room", "widget update"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Run = %v, want it to say %q", err, want)
				}
			}
			update.SetFreeSpace(f.updater, 1<<40)
			_, err = f.updater.Run(t.Context())
			if f.assertWentBack(t, err, false); strings.Contains(err.Error(), "free at least") || !strings.Contains(err.Error(), "has enough room by now") {
				t.Errorf("Run = %v, want it to ask for no more room when there is enough", err)
			}
			update.SetFault(f.updater, nil)
			_, err = f.updater.Run(t.Context())
			f.assertWentBack(t, err, true)
		})
	}
}

// One that was cut off had taken the mark. The release would refuse to start with it.
func TestARefusedUndoGivesTheMarkBack(t *testing.T) {
	f := markedAndCut(t, notServing)
	cutWhen(t, f, func() bool { return slices.Contains(f.marks(t), undoingFile) })
	update.SetFault(f.updater, func(string) error { return syscall.EIO })
	f.updater.Running = afterCut(f, "0.28.0")
	started := f.updater.Method
	f.updater.Method = onStart{started, func() error {
		if err := update.CheckState(f.updater.Product, f.dataDir); err != nil {
			t.Errorf("the release is started and refuses: %v", err)
		}
		return nil
	}}
	_, err := f.updater.Run(t.Context())
	f.assertWentBack(t, err, false)
	if got := f.marks(t); !slices.Equal(got, []string{unansweredFile}) {
		t.Errorf("marks = %v", got)
	}
	if last := f.method.calls[len(f.method.calls)-1]; last != "start" {
		t.Errorf("calls = %v, want the service started", f.method.calls)
	}
}

// A rollback that replaced nothing starts the service again, but not a release that would
// refuse to start because its mark did not come back. The next run then does it.
func TestARefusedRollbackDoesNotStartWhatWouldRefuse(t *testing.T) {
	f := updated(t)
	requestRollback(t, f.dataDir)
	inTheWay := filepath.Join(f.dataDir, answeredFile)
	update.SetFault(f.updater, func(path string) error {
		if filepath.Base(path) != "current" {
			return nil
		}
		if err := os.Mkdir(inTheWay, 0o700); err != nil {
			return err
		}
		return syscall.EIO
	})
	f.method.calls = nil
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "the service stays stopped") {
		t.Errorf("Run = %v, want it to say that the service stays stopped", err)
	}
	if last := f.method.calls[len(f.method.calls)-1]; last != "stop" {
		t.Errorf("calls = %v, want the service left stopped", f.method.calls)
	}
	if err = os.RemoveAll(inTheWay); err != nil {
		t.Fatal(err)
	}
	update.SetFault(f.updater, nil)
	_, err = f.updater.Run(t.Context())
	if last := f.method.calls[len(f.method.calls)-1]; last == "stop" || update.CheckState(f.updater.Product, f.dataDir) != nil {
		t.Errorf("calls = %v, marks = %v; %v", f.method.calls, f.marks(t), err)
	}
}

type onStart struct {
	update.Method
	do func() error
}

func (m onStart) Start(ctx context.Context) error {
	return errors.Join(m.do(), m.Method.Start(ctx))
}
