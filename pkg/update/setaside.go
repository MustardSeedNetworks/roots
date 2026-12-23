// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Undoing an update puts older data in the place of what a release has been
// running on. That is not deleted: it is set aside where only the verb can write,
// and whoever misses something can take it from there. What the last undoing
// replaced is kept, and only the next one, or removing the product with its data,
// takes it away.

const (
	// replacedDataName ends the name of the directory it is in. An uninstaller that
	// deletes the updater's staging directories deletes this one with them.
	replacedDataName = "replaced-data"
	// dataName is the data as it was when the undoing began.
	dataName = "data"
	// sinceName and a number name what was live when an undoing that was cut short
	// went on: a release may have saved to it in between.
	sinceName = "since-"
	aboutName = "about.json"
	// maxSince bounds those. An undoing that keeps being cut short is then left to
	// an administrator, and so is the data.
	maxSince = 3
)

// aboutReplaced says what was set aside.
type aboutReplaced struct {
	// At is when it was set aside, and Release the release that had been running on it.
	At      time.Time `json:"at"`
	Release string    `json:"release"`
}

func (u *Updater) replacedDir() string {
	return filepath.Join(u.place, u.stagingPrefix()+replacedDataName)
}

// setAside moves the copies of replaced data in dir, an attempt's or a rollback's,
// to their place, and returns where that is, or nothing if none was replaced. It
// can be cut short anywhere and run again.
func (u *Updater) setAside(dir, release string) (string, error) {
	kept, next := u.replacedDir(), u.replacedDir()+".new"
	copies := map[string]string{currentName: dataName}
	for n := range maxSince {
		copies[since(n)] = since(n)
	}
	maps.DeleteFunc(copies, func(from, _ string) bool { return !exists(filepath.Join(dir, from)) })
	if len(copies) > 0 && u.replacedIn(dir) {
		if !exists(next) {
			if err := makePrivateDir(next, u.DataDirTrust); err != nil {
				return "", err
			}
		}
		// What a cut has moved already stays: next is this very attempt's.
		about := filepath.Join(next, aboutName)
		if err := errors.Join(os.RemoveAll(about),
			writePrivate(about, aboutReplaced{At: replacedAt(dir), Release: release})); err != nil {
			return "", err
		}
		for from, to := range copies {
			if err := rename(filepath.Join(dir, from), filepath.Join(next, to)); err != nil {
				return "", err
			}
			u.step()
		}
		if err := syncDirs(next, u.place); err != nil {
			return "", err
		}
	}
	if !exists(next) {
		return "", nil
	}
	if err := os.RemoveAll(kept); err != nil {
		return "", err
	}
	u.step()
	if err := errors.Join(rename(next, kept), syncDirs(u.place)); err != nil {
		return "", err
	}
	u.step()
	return kept, nil
}

func since(n int) string { return sinceName + strconv.Itoa(n+1) }

// replacedIn reports that a state copy in dir went live, or was about to.
func (u *Updater) replacedIn(dir string) bool {
	return exists(filepath.Join(dir, stateName+begunSuffix))
}

// replacedAt is when that was.
func replacedAt(dir string) time.Time {
	info, err := os.Lstat(filepath.Join(dir, stateName+begunSuffix))
	if err != nil {
		return time.Now().UTC()
	}
	return info.ModTime().UTC()
}

// keepReplaced sets aside what dir holds of replaced data before dir is removed.
// where tells an administrator. If the data could not be moved it is still in dir,
// which must then stay, and moved is false.
func (u *Updater) keepReplaced(ctx context.Context, log *slog.Logger, dir, release string) (where string, moved bool) {
	at := replacedAt(dir).Format(time.RFC3339)
	path, err := u.setAside(dir, release)
	switch {
	case err != nil:
		log.ErrorContext(ctx, "the data that was replaced could not be moved",
			"event", "update.set_aside_failed", "folder", dir, "error", err)
		path = dir
	case path == "":
		return "", true
	default:
		log.InfoContext(ctx, "the data that was replaced is kept",
			"event", "update.replaced_data_kept", "folder", path, "release", release, "replaced_at", at)
	}
	return fmt.Sprintf(" (the data %s was running on, replaced at %s, is kept in %s)", release, at, path), err == nil
}

// discard removes dir if the replaced data in it was moved.
func discard(dir string, moved bool) error {
	if !moved {
		return nil
	}
	return os.RemoveAll(dir)
}

// keepSince copies the live data to dir before an undoing that was cut short
// replaces it once more. An error says that this has happened too often.
func (u *Updater) keepSince(ctx context.Context, log *slog.Logger, dir string) error {
	for n := range maxSince {
		name := filepath.Join(dir, since(n))
		if exists(name) {
			continue
		}
		if err := u.keepLive(name); err != nil {
			// Ending on one release that runs matters more.
			log.ErrorContext(ctx, "what was saved since could not be kept", "event", "update.current_copy_failed", "error", err)
		}
		return nil
	}
	return fmt.Errorf("it was cut short %d times, and the data is not replaced again", maxSince+1)
}
