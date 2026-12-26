// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package instance_test

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// An updater that runs as root asks in a directory of the service's account. A pipe there
// must not keep it waiting for somebody to write.
func TestAPipeIsNoLockFile(t *testing.T) {
	for name, ask := range map[string]func(dir string) error{
		"Acquire": func(dir string) error {
			_, err := instance.Acquire(dir)
			return err
		},
		"Probe": func(dir string) error {
			_, _, err := instance.Probe(dir)
			return err
		},
		"Published": func(dir string) error {
			_, err := instance.Published(dir)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := syscall.Mkfifo(filepath.Join(dir, instance.LockFileName), 0o600); err != nil {
				t.Fatal(err)
			}
			got := make(chan error, 1)
			go func() { got <- ask(dir) }()
			select {
			case err := <-got:
				if !errors.Is(err, instance.ErrNotLockFile) {
					t.Errorf("%s = %v, want ErrNotLockFile", name, err)
				}
			case <-time.After(10 * time.Second):
				t.Errorf("%s waits for a writer", name)
			}
		})
	}
}
