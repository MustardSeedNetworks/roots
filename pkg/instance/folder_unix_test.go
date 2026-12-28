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
	"github.com/MustardSeedNetworks/roots/pkg/supportbundle"
)

func TestAPipeInTheFoldersPlaceIsRefusedAtOnce(t *testing.T) {
	t.Parallel()
	for name, open := range map[string]func(dir string) error{
		"Probe":     func(dir string) error { _, _, err := instance.Probe(dir); return err },
		"Published": func(dir string) error { _, err := instance.Published(dir); return err },
		"Recover":   supportbundle.Recover, // which Acquire calls
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "data")
			if err := syscall.Mkfifo(dir, 0o600); err != nil {
				t.Fatal(err)
			}
			answer := make(chan error, 1)
			go func() { answer <- open(dir) }()
			select {
			case err := <-answer:
				if !errors.Is(err, syscall.ENOTDIR) {
					t.Errorf("got %v, want ENOTDIR", err)
				}
			case <-time.After(5 * time.Second):
				t.Error("no answer within five seconds")
			}
		})
	}
}
