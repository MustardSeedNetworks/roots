// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/regularfile"
)

// A pipe can take a file's place between the listing and the copy. The copy
// before an update holds the run lock, so it must not wait for the pipe.
func TestCopyFileDoesNotWaitForAPipe(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	path := filepath.Join(src, "widget.db")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	from, err := os.OpenRoot(src)
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	to, err := os.OpenRoot(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer to.Close()

	// With someone at its other end a pipe opens at once, and then has nothing
	// to read.
	for _, attended := range []bool{false, true} {
		if attended {
			other, openErr := os.OpenFile(path, os.O_RDWR, 0)
			if openErr != nil {
				t.Fatal(openErr)
			}
			defer other.Close()
		}
		done := make(chan error, 1)
		go func() { done <- copyFile(from, to, "widget.db", 0o600) }()
		select {
		case err = <-done:
			if !errors.Is(err, regularfile.ErrNot) {
				t.Errorf("attended %v: copyFile = %v, want ErrNot", attended, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("attended %v: it waits", attended)
		}
		if _, err = to.Lstat("widget.db"); !os.IsNotExist(err) {
			t.Errorf("attended %v: something was copied: %v", attended, err)
		}
	}
}

// After a rollback the older release reads the mark a newer one made.
func TestTheLiveMarkOfANewerReleaseIsRead(t *testing.T) {
	dir := t.TempDir()
	mark := []byte(`{"state":"older","since":"2027-01-01T00:00:00Z"}`)
	if err := os.WriteFile(filepath.Join(dir, LiveName), mark, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := (&Updater{DataDir: dir}).liveState(); got != liveOlder {
		t.Errorf("liveState = %q, want %q", got, liveOlder)
	}
}
