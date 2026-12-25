// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A rollback point is of one update. It cannot be used once another release has been
// installed by hand, or if it does not hold the packages that the installed release's
// updater needs. It is then only a copy of old data, and an offer that fails.

// dropStalePoint removes a rollback point that cannot be used, and the offer first. The
// caller holds [Updater.holdRunning]. whole makes an updater for the installed package,
// and is only called if there is a point.
func (u *Updater) dropStalePoint(ctx context.Context, whole func() (*Updater, error)) {
	running := strings.TrimPrefix(u.Running, "v")
	if _, ok := parseVersion(running); !ok || u.unfinished() || u.mixed() {
		return
	}
	dir := u.rollbackDir()
	var point RollbackPoint
	folder, err := openPrivateDir(dir, u.DataDirTrust)
	if err == nil {
		defer folder.Close()
		err = readMark(folder, pointName, &point)
	}
	if errors.Is(err, fs.ErrNotExist) {
		// Without a point there is nothing to offer, unless the next update takes one over.
		if old, oldErr := u.oldFolders(); oldErr == nil && len(old) == 0 {
			u.forgetRollbackPoint(ctx)
		}
	}
	if err != nil {
		return
	}
	if point.Version == running {
		// Installed by hand, it cannot go back, but the copy is of its own data. It may
		// be the only one that this release can read.
		u.forgetRollbackPoint(ctx)
		u.log().InfoContext(ctx, "the copy of the data from before the last update is kept until the next one",
			"event", "update.state_copy_kept", "folder", filepath.Join(dir, stateName), "version", point.Version)
		return
	}
	stale := staleVersion(point, running)
	if stale == "" {
		by, wholeErr := whole()
		if wholeErr == nil {
			stale, wholeErr = by.missingFrom(folder, point)
		}
		if wholeErr != nil {
			u.log().WarnContext(ctx, "whether going back can work is not known",
				"event", "update.rollback_point_unknown", "folder", dir, "error", wholeErr)
			return
		}
	}
	if stale == "" {
		return
	}
	u.forgetRollbackPoint(ctx)
	// What else is in the folder says which releases to skip, and stays. The packages
	// go first: without them a point that a cut leaves behind restores nothing.
	for _, name := range []string{previousName, nextName, stateName, pointName} {
		if err = folder.RemoveAll(name); err != nil {
			u.log().WarnContext(ctx, "a way back that cannot be used was not removed",
				"event", "update.rollback_point_kept", "folder", dir, "reason", stale, "error", err)
			return
		}
		u.step()
	}
	u.log().InfoContext(ctx, "removed a way back that cannot be used", "event", "update.rollback_point_removed",
		"version", point.Version, "reason", stale)
}

func staleVersion(point RollbackPoint, running string) string {
	if point.ReplacedBy == running {
		return ""
	}
	return fmt.Sprintf("it is from the update to %s, and %s is installed", point.ReplacedBy, running)
}

// missingFrom says what a rollback to point needs and folder does not hold, if anything.
func (u *Updater) missingFrom(folder *os.Root, point RollbackPoint) (string, error) {
	previous, err := u.Method.Asset(point.Version, u.GOARCH)
	if err != nil {
		return "", err
	}
	next, err := u.Method.Asset(point.ReplacedBy, u.GOARCH)
	if err != nil {
		return "", err
	}
	for _, name := range []string{stateName, filepath.Join(previousName, previous), filepath.Join(nextName, next)} {
		switch _, err = folder.Lstat(name); {
		case errors.Is(err, fs.ErrNotExist):
			return "it does not hold " + name, nil
		case err != nil:
			return "", err
		}
	}
	return "", nil
}
