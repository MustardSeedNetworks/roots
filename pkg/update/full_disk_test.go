// SPDX-License-Identifier: BUSL-1.1

//go:build linux || darwin || windows

package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// smallDiskMB is little more than an update of a megabyte of data asks for.
const smallDiskMB = 480

// A release that never comes up fills the disk to the last byte, in the data or
// beside it. The old one has to come back by itself, and what was revoked since
// must not work again.
func TestAFullDiskDoesNotBarTheWayBack(t *testing.T) {
	for name, where := range map[string]func(*fixture) string{
		"with its data": func(f *fixture) string { return filepath.Join(f.dataDir, "filler") },
		"beside it":     func(f *fixture) string { return filepath.Join(filepath.Dir(f.dataDir), "filler") },
	} {
		t.Run(name, func(t *testing.T) {
			useSmallDisk(t)
			f := newFixture(t, "0.28.0", "v0.29.0")
			token := filepath.Join(f.dataDir, "token")
			writeFile(t, token, "works")
			writeFile(t, filepath.Join(f.dataDir, "data"), strings.Repeat("x", 1<<20))
			f.updater.AfterRestore = func(_ context.Context, newer, prepared string) error {
				state, err := os.ReadFile(filepath.Join(newer, "token"))
				if string(state) == "revoked" {
					writeFile(t, filepath.Join(prepared, "token"), "revoked")
				}
				return err
			}
			f.healthy = func(version string) bool {
				if version != "0.29.0" {
					return true
				}
				if len(heldFiles(t, f)) != 2 {
					t.Error("no room is held while the new release starts")
				}
				writeFile(t, token, "revoked")
				fill(t, where(f))
				return false
			}
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
				t.Fatalf("Run = %v, want the old release back", err)
			}
			for name, want := range map[string]string{"installed": "v0.28.0", "widget.db": "results", "token": "revoked"} {
				if got := f.read(t, name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			wantHeldBack(t, f)
			if left := heldFiles(t, f); len(left) != 0 {
				t.Errorf("the room is still held: %v", left)
			}
		})
	}
}

// The data can be on a disk of its own, and the updater's folder on another. The
// room held there is no help when the disk of the data is full.
func TestAFullDiskOfItsOwnDoesNotBarTheWayBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the updater's folder is beside the data, on the same volume")
	}
	disk := smallDisk(t)
	f := newFixture(t, "0.28.0", "v0.29.0")
	if err := os.CopyFS(disk, os.DirFS(f.dataDir)); err != nil {
		t.Fatal(err)
	}
	f.dataDir, f.method.dataDir, f.updater.DataDir = disk, disk, disk
	ownPlace(t, disk)
	f.healthy = func(version string) bool {
		if version == "0.29.0" {
			writeFile(t, filepath.Join(disk, "widget.db"), "migrated")
			fill(t, filepath.Join(disk, "filler"))
		}
		return version != "0.29.0"
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the old release back", err)
	}
	wantHeldBack(t, f)
	for name, want := range map[string]string{"installed": "v0.28.0", "widget.db": "results"} {
		if got := f.read(t, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// Another program can fill the disk to the last byte before the new release's first
// start. That start can leave no mark, but its refusal has to get through. One whose
// first start had room has failed.
func TestARefusalOnAFullDisk(t *testing.T) {
	for name, first := range map[string]bool{"of the first start": true, "of the second": false} {
		t.Run(name, func(t *testing.T) {
			useSmallDisk(t)
			f := newFixture(t, "0.28.0", "v0.29.0")
			f.healthy = func(version string) bool {
				if version != "0.29.0" {
					return true
				}
				if !first {
					update.NextStart()
					startWith(t, f, 1)
				}
				fill(t, filepath.Join(filepath.Dir(f.dataDir), "filler"))
				for range 2 {
					update.NextStart()
					startWith(t, f, tooMuch)
				}
				return false
			}
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
				t.Fatalf("Run = %v, want the old release back", err)
			}
			want := update.CauseFailed
			if first {
				want = update.CauseNoRoom
			}
			if shown := wantUndone(t, f, "0.28.0", "0.29.0"); shown.Cause != want || shown.Until.IsZero() != first {
				t.Errorf("shown %+v, want the cause %q", shown, want)
			}
		})
	}
}

// wantHeldBack wants the update to v0.29.0 not tried again every night.
func wantHeldBack(t *testing.T, f *fixture) {
	t.Helper()
	if held, found := f.updater.HeldBack(); !found || held.Version != "0.29.0" || held.Until.IsZero() {
		t.Errorf("held back: %+v, %v; want 0.29.0 for a while", held, found)
	}
}

// What is free by the updater's own figure can be gone when it asks for it. Then
// the update ends with the service up and nothing left behind.
func TestAnUpdateThatCannotHoldTheRoomEndsEarly(t *testing.T) {
	useSmallDisk(t)
	f := newFixture(t, "0.28.0", "v0.29.0")
	fill(t, filepath.Join(filepath.Dir(f.dataDir), "filler"))
	update.SetFreeSpace(f.updater, 1<<40)
	if _, err := f.updater.Run(t.Context()); err == nil || errors.Is(err, update.ErrRolledBack) {
		t.Errorf("Run = %v, want it refused", err)
	}
	if slices.Contains(f.method.calls, "stop") {
		t.Errorf("the service was touched: %v", f.method.calls)
	}
	if left := heldFiles(t, f); len(left) != 0 {
		t.Errorf("the room is still held: %v", left)
	}
}

// useSmallDisk makes t.TempDir a folder on a small disk. Nothing may have called it before.
func useSmallDisk(t *testing.T) {
	t.Helper()
	disk := smallDisk(t)
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} { // the last two on Windows
		t.Setenv(name, disk)
	}
}

// outsideTempDir is a directory from before that. Its parent is its own as well: the
// updater keeps its folders there when a disk mounted on it is the data directory.
func outsideTempDir(t *testing.T) string {
	t.Helper()
	parent, err := os.MkdirTemp("", "small-disk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	dir := filepath.Join(parent, "disk")
	if err = os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fill writes to path until the disk takes no more byte.
func fill(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		if update.DiskFull(err) {
			return
		}
		t.Fatal(err)
	}
	defer file.Close()
	for size := 1 << 20; size > 0; {
		if _, err = file.Write(make([]byte, size)); err == nil {
			err = file.Sync()
		}
		switch {
		case update.DiskFull(err):
			size /= 2
		case err != nil:
			t.Fatal(err)
		}
	}
}
