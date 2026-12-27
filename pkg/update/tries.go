// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// What an administrator asked to install stays where it is until the attempt is on record. A run that ends
// while it copies the data leaves it waiting, so the next one answers it. If every run ended
// there, the service would be stopped again and again, so the runs count what they begin.

// triesName is that count, in the updater's private directory.
const triesName = "tries.json"

// maxTries is how often a request is begun.
const maxTries = 2

type requestTries struct {
	Request Request `json:"request"`
	Tries   int     `json:"tries"`
}

// errTooManyTries is why such a request is dropped.
var errTooManyTries = errors.New("the update was cut short twice before the installation began, so it is not tried again by itself; ask again")

// tries is how many runs have begun req and ended before the attempt was on record.
func (u *Updater) tries(req Request) int {
	var noted requestTries
	if readPrivate(u.runningDir(), triesName, u.DataDirTrust, &noted) != nil || !noted.Request.same(req) {
		return 0
	}
	return noted.Tries
}

// countTry comes before the service is stopped. A request that cannot be counted is dropped
// now, so that it is not begun for ever, and so is an automatic one, which comes again the
// next night.
func (u *Updater) countTry(ctx context.Context) error {
	if u.answers == nil || u.answers.Trigger == TriggerAutomatic {
		return u.dropAnswered()
	}
	private, err := u.ownRunningDir()
	if err == nil {
		err = errors.Join(private.Close(), writePrivate(filepath.Join(u.runningDir(), triesName),
			requestTries{Request: *u.answers, Tries: u.tries(*u.answers) + 1}))
	}
	if err != nil {
		u.log().WarnContext(ctx, "if this run is ended before the installation begins, the update has to be asked for again",
			"event", "update.try_not_counted", "error", err)
		return u.dropAnswered()
	}
	return nil
}

// leaveOutAnswered takes the request that this run answers out of state, the copy of the data
// to go back to: it would ask for the same release again. Another one stays in it.
func (u *Updater) leaveOutAnswered(state string) error {
	if u.answers == nil {
		return nil
	}
	taken, err := takeSame(state, *u.answers)
	if taken {
		err = syncDirs(state)
	}
	if err != nil {
		return fmt.Errorf("leave the request out of the copy: %w", err)
	}
	return nil
}

func (u *Updater) forgetTries() error {
	return ignoreMissing(os.Remove(filepath.Join(u.runningDir(), triesName)))
}
