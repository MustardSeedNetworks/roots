// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// keepingName is the record of an update that is on, until its way back is kept. It is
// in the staging directory, which becomes the rollback point, and so goes along.
const keepingName = "keeping.json"

// keepCutShort is an update that was cut off after it was on, but before its way back
// was kept, and the folder that has it.
func (u *Updater) keepCutShort() (dir string, a attempt, found bool) {
	entries, err := os.ReadDir(u.place)
	if err != nil {
		return "", attempt{}, false
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() != u.rollbackName() && !strings.HasPrefix(entry.Name(), u.stagingPrefix()) {
			continue
		}
		dir = filepath.Join(u.place, entry.Name())
		// One that could not be kept is being removed.
		if !exists(filepath.Join(dir, disposableName)) && readPrivate(dir, keepingName, u.DataDirTrust, &a) == nil {
			return dir, a, true
		}
	}
	return "", attempt{}, false
}

// finishKeeping ends an update that keepCutShort found.
func (u *Updater) finishKeeping(ctx context.Context, log *slog.Logger, dir string, a attempt) (string, error) {
	log = log.With("from", a.From, "to", a.To, "method", u.Method.Name())
	log.WarnContext(ctx, "an update was cut short once it was on; keeping its way back", "event", "update.resumed")
	ctx = context.WithoutCancel(ctx)
	u.keepRollbackPoint(ctx, log, dir, a)
	if running := strings.TrimPrefix(u.Running, "v"); running != a.To {
		return "", fmt.Errorf("the update to %s was cut short once it was on; %w: %s", a.To, ErrSuperseded, running)
	}
	return a.To, nil
}

// keepRollbackPoint makes the finished update's directory the rollback point, in place
// of the last one, but never of one that a rollback was cut off on and nobody can read.
// It can be cut short anywhere and run again. A failure leaves the update installed and
// only loses the way back, so it is logged and told with the outcome, not returned.
func (u *Updater) keepRollbackPoint(ctx context.Context, log *slog.Logger, dir string, a attempt) {
	point := RollbackPoint{Version: a.From, ReplacedBy: a.To, At: time.Now().UTC()}
	if info, err := os.Lstat(filepath.Join(dir, keepingName)); err == nil {
		point.At = info.ModTime().UTC() // when the update began, also after a cut
	}
	kept := u.rollbackDir()
	var err error
	if dir != kept {
		u.forget(ctx, undoneFile)
		_, err = u.held()
		u.asideUnusable(ctx, holdName, err)
		// A rollback asks for both packages before it touches anything.
		if _, lost := u.verifyKept(filepath.Join(dir, a.To), a.To); lost != nil && u.notRepaired[a.To] != nil {
			err = u.notRepaired[a.To]
		} else {
			err = u.moveToPoint(dir, point)
		}
	}
	u.tellUndone(ctx)
	if err == nil {
		err = writeFile(u.DataDir, RollbackName, point)
	}
	if err == nil {
		u.step()
		err = os.Remove(filepath.Join(kept, keepingName))
	}
	if err == nil {
		u.step()
		log.InfoContext(ctx, "rollback point kept", "event", "update.rollback_point_kept", "version", a.From)
		return
	}
	log.ErrorContext(ctx, "the rollback point was not kept", "event", "update.rollback_point_failed", "error", err)
	u.noWayBack = says(fmt.Errorf("going back to %s is not possible: %w", a.From, err),
		textCannotGoBack, apierr.Values{"version": a.From})
	u.forgetRollbackPoint(ctx)
	for _, left := range []string{dir, kept} {
		if exists(filepath.Join(left, keepingName)) {
			if err = removeDisposable(left, u.DataDirTrust); err != nil {
				log.WarnContext(ctx, "what the update left could not be removed",
					"event", "update.leftover_not_removed", "folder", left, "error", err)
			}
		}
	}
}

// moveToPoint gives work the form and the name of the rollback point.
func (u *Updater) moveToPoint(work string, point RollbackPoint) error {
	for from, to := range map[string]string{point.Version: previousName, point.ReplacedBy: nextName} {
		err := rename(filepath.Join(work, from), filepath.Join(work, to))
		if errors.Is(err, fs.ErrNotExist) && exists(filepath.Join(work, to)) {
			err = nil // before the cut
		}
		if err != nil {
			return err
		}
		u.step()
	}
	encoded, err := json.Marshal(point)
	if err != nil {
		return err
	}
	path := filepath.Join(work, pointName)
	if err = u.failing(path); err != nil {
		return err
	}
	if err = atomicfile.WriteFile(path, append(encoded, '\n'), 0o600); err != nil {
		return err
	}
	u.step()
	if err = u.damageIn(u.rollbackDir()); err != nil {
		return err
	}
	if err = u.keepUnread(work); err != nil {
		return err
	}
	if err = os.RemoveAll(u.rollbackDir()); err != nil {
		return err
	}
	u.step()
	if err = rename(work, u.rollbackDir()); err != nil {
		return err
	}
	u.step()
	return nil
}
