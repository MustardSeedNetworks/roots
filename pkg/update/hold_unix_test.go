// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// The service account could put anything in the lock's place. A second name is
// what a restore that was cut short leaves, and must not keep it unfinished.
func TestRunLockRefusesWhatIsNotAFile(t *testing.T) {
	for name, tt := range map[string]struct {
		plant  func(lock string) error
		refuse bool
	}{
		"a link":        {func(lock string) error { return os.Symlink("other", lock) }, true},
		"a pipe":        {func(lock string) error { return syscall.Mkfifo(lock, 0o600) }, true},
		"a directory":   {func(lock string) error { return os.Mkdir(lock, 0o700) }, true},
		"a second name": {func(lock string) error { return os.Link(filepath.Join(filepath.Dir(lock), "other"), lock) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "other"), "")
			if err := tt.plant(filepath.Join(dir, update.RunLockName)); err != nil {
				t.Fatal(err)
			}
			release, err := update.NewRunGuard(dir).Acquire()
			if err == nil {
				release()
			}
			if (err != nil) != tt.refuse || errors.Is(err, update.ErrRunLockHeld) {
				t.Errorf("Acquire = %v, want a refusal: %v", err, tt.refuse)
			}
		})
	}
}
