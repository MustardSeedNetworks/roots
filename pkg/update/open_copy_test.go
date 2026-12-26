// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// A full disk can keep the updater from refusing a start by hand while it copies the current
// data. What such a process saves late is in no copy, so the data stay. The next run copies
// them again.
func TestDataUsedWhileTheyAreCopiedOnAFullDiskAreNotReplaced(t *testing.T) {
	for name, started := range map[string]bool{"started by hand": true, "left alone": false} {
		t.Run(name, func(t *testing.T) {
			f := markedAndCut(t, notServing)
			update.SetFault(f.updater, func(path string) error {
				switch filepath.Base(path) {
				case undoingFile:
					return noRoomLeft()
				case "current":
					if started {
						lock, err := instance.Acquire(f.updater.LockDir)
						if err != nil {
							t.Fatal(err)
						}
						writeFile(t, filepath.Join(f.dataDir, "widget.db"), "of the new release")
						if err = lock.Release(); err != nil {
							t.Fatal(err)
						}
					}
				}
				return nil
			})
			_, err := f.updater.Run(t.Context())
			f.assertWentBack(t, err, !started)
			if !started {
				return
			}
			if !strings.Contains(err.Error(), "was started by hand while they were copied") {
				t.Errorf("Run = %v, want it to say why", err)
			}
			if got := f.method.calls[len(f.method.calls)-1]; got == "stop" {
				t.Error("the service is down")
			}
			writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved late")
			update.SetFault(f.updater, nil)
			f.updater.Running = afterCut(f, "0.28.0")
			_, err = f.updater.Run(t.Context())
			f.assertWentBack(t, err, true)
			if !savedSomewhere(t, filepath.Dir(f.dataDir), "saved late") {
				t.Error("what was saved late is gone")
			}
		})
	}
}
