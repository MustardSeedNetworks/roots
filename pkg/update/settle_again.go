// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// The verb's --settle run comes again every few minutes: an updater that was ended while
// the computer keeps running can leave the service down, and the next boot or night is far
// off. A run that finds nothing to do only reads, and says nothing. What a boot can have
// left is looked at by the first run after it.

// settlingName says in the updater's private directory what the runs since the last boot
// have tried. The service account can write the status, so that is not kept there.
const settlingName = "settling.json"

const (
	// settleEvery is how often the packages run it.
	settleEvery = 5 * time.Minute
	// settleSoon is how many runs in a row try to finish an update. Later ones wait for
	// settleLater since the last: what keeps it from being finished needs somebody then.
	settleSoon  = 3
	settleLater = time.Hour
)

// settling is what settlingName holds.
type settling struct {
	Boot  string    `json:"boot"`
	Tries int       `json:"tries,omitempty"`
	Last  time.Time `json:"last,omitzero"`
	// Stop is the stop of the service that the tries are counted from, if one was noted.
	Stop time.Time `json:"stop,omitzero"`
}

// next is when a repeated run may try again, or zero if the next one may.
func (s settling) next() time.Time {
	if s.Tries < settleSoon {
		return time.Time{}
	}
	return s.Last.Add(settleLater)
}

// due reports whether a repeated run may try now. A clock that was set back does not make
// it wait longer.
func (s settling) due(now time.Time) bool {
	return !now.Before(s.next()) || now.Before(s.Last)
}

// loadSettling is the record of this boot. first reports that there is none yet.
func (u *Updater) loadSettling(boot string) (s settling, first bool) {
	if err := readPrivate(u.runningDir(), settlingName, u.DataDirTrust, &s); err != nil || s.Boot != boot {
		return settling{Boot: boot}, true
	}
	return s, false
}

func (u *Updater) saveSettling(s settling) error {
	private, err := u.ownRunningDir()
	if err != nil {
		return err
	}
	if err = private.Close(); err != nil {
		return err
	}
	return writePrivate(filepath.Join(u.runningDir(), settlingName), s)
}

// nothingToSettle reports whether a --settle run ends at once. It only reads, unless it is
// the first since the boot, or there is something to finish and it is time to try.
func (c CLI) nothingToSettle(ctx context.Context) bool {
	if c.DataDir == "" {
		return false // the run says why
	}
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return false
	}
	u.LockDir = c.LockDir
	boot, err := bootID()
	if err != nil {
		if onceAnHour() {
			c.Log.WarnContext(ctx, "the first run after a start of the computer cannot be told from a later one",
				"event", "update.boot_unknown", "error", err)
		}
		return false
	}
	if !u.unfinished() {
		_ = os.Remove(filepath.Join(u.runningDir(), waitingName)) // somebody else has finished it
	}
	_, over := c.hasWaited(ctx)
	if _, overdue := c.overdue(false); (over || overdue) && !u.unfinished() {
		return false
	}
	s, first := u.loadSettling(boot)
	// What another update could not finish does not make a service wait that was just stopped.
	if note, noteErr := u.readStopNote(); noteErr == nil && !note.Began.Equal(s.Stop) {
		s.Tries, s.Last, s.Stop = 0, time.Time{}, note.Began
	}
	toDo := u.unfinished() || exists(u.stoppedNote()) || u.leftToStart() || c.downWithoutRecord(ctx)
	inUse := toDo && c.inUse() // an upgrade by hand is settled while the service runs
	toDo = toDo || leftUpgrade != nil && leftUpgrade(c.Product.WindowsService)
	switch {
	case first:
	case !toDo && s.Tries == 0:
		return true
	case toDo && (!s.due(time.Now()) || inUse):
		return true
	}
	if running, runErr := u.updateRunning(); runErr == nil && running {
		return true
	}
	if u.unfinished() && c.waitsForPackages(ctx, u, boot) {
		return true
	}
	if toDo {
		s.Tries, s.Last = s.Tries+1, time.Now().UTC()
	} else {
		s.Tries, s.Last = 0, time.Time{}
	}
	if err = u.saveSettling(s); err != nil {
		return c.unrecorded(ctx, err, inUse)
	}
	if first {
		if err = u.noteAsked(boot); err != nil {
			c.Log.WarnContext(ctx, "an update that was asked for before the computer started waits for the nightly run",
				"event", "update.request_not_noted", "error", err)
		}
	}
	return !toDo && !first
}

// unrecorded is [CLI.nothingToSettle] while a full disk, say, keeps the runs from being
// counted. Each then looks like the first since the boot and tries at once, which also ends
// it soon after there is room. That it was said is not on the disk either, so it is said
// once an hour, by the clock.
func (c CLI) unrecorded(ctx context.Context, why error, inUse bool) bool {
	if onceAnHour() {
		c.Log.WarnContext(ctx, "the runs that look for an unfinished update cannot be counted, so each of them does all "+
			"its work, every few minutes", "event", "update.settling_not_recorded", "error", why)
	}
	return inUse
}

// onceAnHour is true for one of an hour's repeated runs, by the clock.
func onceAnHour() bool { return time.Now().Minute() < int(settleEvery.Minutes()) }

// inUse reports that an update which a run has put off is not finished now because somebody
// works with the data. That run started the service again, and one that comes every few
// minutes must not keep stopping it. The nightly run tries.
func (c CLI) inUse() bool {
	if last, _, err := LoadStatus(c.DataDir); err != nil || last.Outcome == OutcomeUnsettled {
		return false
	}
	_, held, err := instance.Probe(c.LockDir)
	return err == nil && held
}

// tellNextTry says in the answer and in the status when the next run tries to finish what
// this one could not.
func (c CLI) tellNextTry(ctx context.Context) {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return
	}
	boot, err := bootID()
	if err != nil {
		return
	}
	s, _ := u.loadSettling(boot)
	next := s.next()
	if next.IsZero() {
		return // the next run
	}
	_, _ = fmt.Fprintf(c.Out, "The next try is after %s.\n", next.Format(time.RFC3339))
	st, found, err := LoadStatus(c.DataDir)
	if err == nil && found {
		st.NextTry = next
		err = SaveStatus(c.DataDir, st)
	}
	if err != nil {
		c.Log.WarnContext(ctx, "could not record the next try", "event", "update.status_failed", "error", err)
	}
}
