// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"io/fs"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/callout"
)

// Trigger is why a scheduled run of the update verb installs.
type Trigger string

// The triggers Due reports.
const (
	// TriggerNone means nothing is due: the verb exits before any network call.
	TriggerNone Trigger = ""
	// TriggerRequest is an administrator's Install button.
	TriggerRequest Trigger = "request"
	// TriggerAutomatic is the automatic install opt-in.
	TriggerAutomatic Trigger = "automatic"
)

// Due decides, from the data directory alone, whether a scheduled run of the
// verb installs. A request that is due is left in place: Updater.Run takes it
// once it holds the run lock, so a request made during a run survives the
// run and installs on the next trigger after it. A request is honoured only
// while the [CalloutGate] is open: one left behind after checking was turned
// off, or found before setup is complete, is dropped, and dropped reports
// that. A settings file the verb cannot read drops the request too, so a
// trigger that fires while the file exists cannot run the verb in a loop.
// Nothing is due before setup is complete; a missing setup predicate, or a
// setup state the product cannot read, drops the request and returns the
// error.
func Due(dataDir string, setupComplete func() (bool, error)) (trigger Trigger, settings Settings, dropped bool, err error) {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return TriggerNone, Settings{}, false, err
	}
	defer root.Close()
	_, err = root.Lstat(RequestName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return TriggerNone, Settings{}, false, err
	}
	requested := err == nil
	settings, err = LoadSettings(dataDir)
	if err != nil {
		return TriggerNone, Settings{}, requested, errors.Join(err, removeRequest(root))
	}
	gate, err := CalloutGate(dataDir, setupComplete)
	if err == nil {
		err = gate.Open()
	}
	if errors.Is(err, callout.ErrUnknown) || errors.Is(err, callout.ErrNoPredicate) {
		return TriggerNone, settings, requested, errors.Join(err, removeRequest(root))
	}
	open := err == nil
	switch {
	case requested && !open:
		return TriggerNone, settings, true, removeRequest(root)
	case requested:
		return TriggerRequest, settings, false, nil
	case !open:
		return TriggerNone, settings, false, nil
	case settings.Automatic:
		return TriggerAutomatic, settings, false, nil
	default:
		return TriggerNone, settings, false, nil
	}
}

// StatusFor is the record of an attempt from running to the version it
// installed, given the updater's result.
func StatusFor(at time.Time, running, installed string, err error) Status {
	st := Status{At: at.UTC(), From: running, To: installed, Outcome: OutcomeInstalled}
	switch {
	case err == nil:
	case errors.Is(err, ErrNotNewer):
		st.Outcome = OutcomeUpToDate
	case errors.Is(err, ErrRunActive):
		st.Outcome = OutcomeRunActive
	case errors.Is(err, ErrRolledBack):
		st.Outcome = OutcomeRolledBack
	default:
		st.Outcome = OutcomeFailed
	}
	if err != nil {
		st.Error = err.Error()
	}
	return st
}
