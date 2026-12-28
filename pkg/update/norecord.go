// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
)

// The updater flushes its records, so a power cut damages none. A failing disk, or
// somebody, still can. Without the record of an update or a rollback that was cut off,
// nothing can finish it: its folder stays, and the log and the status name it. But the run
// that was cut off had stopped the service, and that must not stay so, unless the data may
// not be whole or not be the installed release's: it stays down then.

// leftToItselfName says that this was done once. The service may be stopped by hand later.
const leftToItselfName = "left-to-itself.json"

// staysDownName says that the service stays stopped until somebody has moved the folder.
const staysDownName = "stays-down.json"

var errRecordLost = errors.New("an update or a rollback was cut off and cannot be finished, because its record is damaged")

// downWithoutRecord are the folders of [Updater.withoutRecord] if the service is down. Once
// the status says that such a folder is there, somebody else has stopped it.
func (u *Updater) downWithoutRecord(ctx context.Context) []string {
	lost := u.withoutRecord()
	if len(lost) == 0 || u.Health == nil {
		return nil
	}
	if u.Health(ctx, strings.TrimPrefix(u.Running, "v")) == nil {
		return nil
	}
	last, _, err := LoadStatus(u.DataDir)
	if err == nil && strings.Contains(last.Error, leftoverNote) && u.unclearIn(lost) == "" {
		return nil
	}
	return lost
}

// unclearIn is the first of the folders of which it cannot be told that the data are whole
// and that the installed release can work with them, or empty. The damaged record does not
// count. A whole data directory is exchanged in one step. Where the entries are moved one
// by one, MixedName is on the disk before the first and until after the last, and the
// folder has what was moved out.
func (u *Updater) unclearIn(folders []string) string {
	live := u.liveState()
	for _, dir := range folders {
		moving := exists(filepath.Join(dir, stateName+replacedSuffix)) || exists(filepath.Join(dir, forwardStateName+replacedSuffix)) ||
			exists(filepath.Join(dir, currentName+replacedSuffix))
		// The newer data are back, and the package of the older release may still be on.
		ahead := live == liveNewer && !exists(filepath.Join(dir, nextOnName))
		if u.mixed() || u.liveUnread() || moving || ahead {
			return dir
		}
	}
	return ""
}

// withoutRecord are the updater's folders that a run was cut off in, whose record is
// missing or cannot be read, and for which the service has not been started yet.
func (u *Updater) withoutRecord() []string {
	entries, err := os.ReadDir(u.place)
	if err != nil {
		return nil
	}
	var lost []string
	for _, entry := range entries {
		name := entry.Name()
		dir := filepath.Join(u.place, name)
		isPoint := name == u.rollbackName()
		if !entry.IsDir() || !isPoint && !strings.HasPrefix(name, u.stagingPrefix()) ||
			strings.HasPrefix(name, filepath.Base(u.replacedDir())) {
			continue
		}
		folder, err := openPrivateDir(dir, u.DataDirTrust)
		if err != nil {
			continue
		}
		_, done := folder.Lstat(leftToItselfName)
		if err = folder.Close(); err != nil || done == nil {
			continue
		}
		damage := u.damageIn(dir)
		if damage == nil && !isPoint && stoppedFor(dir) {
			if _, doubt := judgeFolder(dir, u.Running, u.DataDirTrust); errors.Is(doubt, errUnmarked) {
				damage = doubt
			}
		}
		if damage != nil {
			lost = append(lost, dir)
		}
	}
	return lost
}

// stoppedFor reports whether the update whose staging directory is dir had stopped the
// service: only then does it begin to copy the data. Without that somebody else has.
func stoppedFor(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return strings.HasPrefix(entry.Name(), stateName)
	})
}

// startWithoutRecord starts the service that a run was cut off with, on the data as it is,
// and ends this run with the reason. The next run does what it is asked to. The caller
// holds the run lock, and the data is of one version.
func (u *Updater) startWithoutRecord(ctx context.Context, log *slog.Logger, folders []string) error {
	if dir := u.unclearIn(folders); dir != "" {
		return u.stayDown(ctx, log, dir)
	}
	// What the service and commands go by.
	if err := u.unmarkLive(); err != nil {
		return err
	}
	for _, dir := range folders {
		var asked askedMark
		if err := readPrivate(dir, askedName, u.DataDirTrust, &asked); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.WarnContext(ctx, "whether the service was stopped before is not known", "event", "update.asked_unread", "error", err)
		}
		if !asked.Down {
			if err := u.Method.Start(ctx); err != nil {
				return says(fmt.Errorf("start the service, which a run that was cut off had stopped: %w", err), textNotStarted, nil)
			}
		}
		log.ErrorContext(ctx, "a run was cut off and its record is damaged, so it cannot be finished; "+
			"the installed release goes on with the data as it is",
			"event", "update.record_lost", "folder", dir, "version", u.Running, "started", !asked.Down)
		if err := atomicfile.WriteFile(filepath.Join(dir, leftToItselfName), []byte("{}\n"), 0o600); err != nil {
			return err
		}
	}
	if reason := u.leftover(ctx); reason != nil {
		return leftToItselfError{reason}
	}
	return errRecordLost
}

// leftToItselfError is [errRecordLost] with nothing but the reason of [Updater.leftover],
// so that the status says no more once the folder is gone.
type leftToItselfError struct{ error }

func (leftToItselfError) Is(target error) bool { return target == errRecordLost }

// stayDown keeps the service from starting, at the next boot too, until somebody has seen
// to the data.
func (u *Updater) stayDown(ctx context.Context, log *slog.Logger, dir string) error {
	log.ErrorContext(ctx, "a run was cut off and its record is damaged; the service stays stopped, because the data may be "+
		"of two versions", "event", "update.record_lost", "folder", dir, "version", u.Running, "started", false)
	data, err := OpenDataDir(u.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()
	if !has(data, undoingName) {
		err = writeIn(data, undoingName, nil, unansweredMode)
	}
	err = errors.Join(err, atomicfile.WriteFile(filepath.Join(dir, staysDownName), []byte("{}\n"), 0o600))
	folder := filepath.Join(dir, stateName)
	// The steps come before the paths, which can be long, and the status keeps only the start.
	return errors.Join(says(fmt.Errorf("%w. It cannot be told whether the data are complete and belong to %s, so the service stays stopped. "+
		"Put the data from before in place, or check the ones that are there; then move the update's folder elsewhere, %s, "+
		"and start the service.\nThe update's folder, with the data from before in %q: %s\nThe data folder: %s",
		errRecordLost, strings.TrimPrefix(u.Running, "v"), u.Product.runUpdate(), stateName, dir, u.DataDir),
		textCheckData, apierr.Values{"data": u.DataDir, "folder": folder, "attempt": dir}), err)
}
