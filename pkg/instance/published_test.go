// SPDX-License-Identifier: BUSL-1.1

package instance_test

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

func TestPublishedReadsWithoutTheLock(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if _, err := instance.Published(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("without a lock file: %v, want it missing", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("reading left %v (%v) behind", entries, err)
	}

	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = lock.SetStarting("updating the database"); err != nil {
		t.Fatal(err)
	}
	if info, readErr := instance.Published(dir); readErr != nil || info.PID != os.Getpid() || info.Starting.Step != "updating the database" {
		t.Errorf("while it starts: %+v, %v", info, readErr)
	}
	if err = lock.Publish(netip.MustParseAddrPort("127.0.0.1:8443"), ""); err != nil {
		t.Fatal(err)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	// It says what is written, not who is alive.
	if info, readErr := instance.Published(dir); readErr != nil || info.Port != 8443 {
		t.Errorf("after the holder went: %+v, %v", info, readErr)
	}
}

// A program that asks in a loop, as an update does, must not make a start fail.
// AcquireOnce is the start of a release from before Acquire tried again.
func TestAskingRefusesNoStart(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		ask     func(dir string)
		acquire func(dir string) (*instance.Lock, error)
	}{
		"Probe": {
			ask:     func(dir string) { _, _, _ = instance.Probe(dir) },
			acquire: instance.Acquire,
		},
		"Published, and a release that tries once": {
			ask:     func(dir string) { _, _ = instance.Published(dir) },
			acquire: instance.AcquireOnce,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			first, err := instance.Acquire(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err = first.Release(); err != nil {
				t.Fatal(err)
			}
			stop, stopped := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(stopped)
				for {
					select {
					case <-stop:
						return
					default:
						tc.ask(dir)
					}
				}
			}()
			defer func() { close(stop); <-stopped }()
			for i := range 2000 {
				lock, acquireErr := tc.acquire(dir)
				if acquireErr != nil {
					t.Fatalf("start %d: %v", i, acquireErr)
				}
				if err = lock.Release(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestAcquireGivesUpOnALockThatIsHeld(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	begun := time.Now()
	_, err = instance.Acquire(dir)
	if _, held := errors.AsType[*instance.HeldError](err); !held {
		t.Errorf("Acquire beside a holder = %v, want a HeldError", err)
	}
	if took := time.Since(begun); took < instance.AcquirePatience {
		t.Errorf("it gave up after %s, want %s", took, instance.AcquirePatience)
	}
}

func TestPublishedRefusesALink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte(`{"pid":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(dir, instance.LockFileName)); err != nil {
		t.Skipf("no links here: %v", err)
	}
	if _, err := instance.Published(dir); !errors.Is(err, instance.ErrNotLockFile) {
		t.Errorf("a link: %v, want ErrNotLockFile", err)
	}
}
