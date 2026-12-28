// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"
	"path/filepath"
	"time"
)

// askedBeforeName is an administrator's request to install that was there when the computer
// started, in the updater's private directory. The run that was to answer it may have ended
// with the computer, for example during the download, and then nothing starts another one:
// the request is written already. It is gone once the request was raised, so a download that
// ends the run each time is begun once after a start and not every few minutes.
const askedBeforeName = "asked-before.json"

type askedBefore struct {
	Boot    string    `json:"boot"`
	Request Request   `json:"request"`
	Noted   time.Time `json:"noted"`
}

// askedLater is how long such a request waits, so that a later run raises it and not the one
// that notes it: that one starts with the computer, maybe before the network is there, and an
// update that cannot reach its source is answered and gone.
const askedLater = settleEvery / 2

// noteAsked is for the first run since the boot. How old the request is does not matter yet:
// the clock may not be set.
func (u *Updater) noteAsked(boot string) error {
	req, found, err := PendingRequest(u.DataDir)
	if err != nil || !found || req.Action != ActionInstall || req.Trigger != TriggerRequest {
		return u.forgetAsked()
	}
	private, err := u.ownRunningDir()
	if err != nil {
		return err
	}
	if err = private.Close(); err != nil {
		return err
	}
	return writePrivate(filepath.Join(u.runningDir(), askedBeforeName), askedBefore{Boot: boot, Request: req, Noted: time.Now().UTC()})
}

// askedBeforeBoot reports that req was there when the computer started, that nothing has raised
// it since, and that it is less than a day old. Each run looks at the clock again, so one that
// is set late decides nothing for good: a request from the future waits until the clock has
// passed it, and one that looks too old may be raised by a later run. If neither happens, the
// nightly run takes it. The note's own time only keeps the run that wrote it from raising the
// request, so a clock that was set back since does not count.
func (u *Updater) askedBeforeBoot(req Request) bool {
	var noted askedBefore
	if readPrivate(u.runningDir(), askedBeforeName, u.DataDirTrust, &noted) != nil || !noted.Request.same(req) {
		return false
	}
	boot, err := bootID()
	since, age := time.Since(noted.Noted), time.Since(req.firstAsked())
	return err == nil && noted.Boot == boot && (since >= askedLater || since < 0) && age >= 0 && age < packagesPatience
}

func (u *Updater) forgetAsked() error {
	return ignoreMissing(os.Remove(filepath.Join(u.runningDir(), askedBeforeName)))
}
