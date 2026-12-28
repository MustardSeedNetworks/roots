// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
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
	// TriggerAutomatic is the automatic install mode, and an automatic install
	// kept while a run was active.
	TriggerAutomatic Trigger = "automatic"
	// TriggerRollback is an administrator's rollback request. It makes no
	// network request, so the callout gate does not hold it.
	TriggerRollback Trigger = "rollback"
)

// Due decides, from the data directory alone, whether a scheduled run of the
// verb runs. A request that is due is left in place: Updater.Run takes it
// once it holds the run lock, so a request made during a run survives the
// run and runs on the next trigger after it. An install request is honoured
// only while the [CalloutGate] is open: one left behind after updates were
// turned off, or found before setup is complete, is dropped, and dropped
// reports that. A kept automatic install ([TriggerAutomatic]) is dropped too
// unless the mode is still automatic. A rollback request calls out nowhere, so it is due whatever
// the gate says. A request or settings file the verb cannot read drops the
// request too, so a trigger that fires while the file exists cannot run the
// verb in a loop. Nothing calls out before setup is complete; a missing setup
// predicate drops the request and returns the error, and so does a setup
// state the product cannot read, unless a rollback is due.
func Due(dataDir string, setupComplete func() (bool, error)) (trigger Trigger, settings Settings, dropped bool, err error) {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return TriggerNone, Settings{}, false, err
	}
	defer root.Close()
	req, requested, err := readRequest(root)
	if err != nil {
		return TriggerNone, Settings{}, requested, errors.Join(err, removeRequest(root))
	}
	settings, err = LoadSettings(dataDir)
	if err != nil {
		return TriggerNone, Settings{}, requested, errors.Join(err, removeRequest(root))
	}
	gate, err := CalloutGate(dataDir, setupComplete)
	if err == nil && requested && req.Action == ActionRollback {
		return TriggerRollback, settings, false, nil
	}
	if err == nil {
		err = gate.Open()
	}
	if errors.Is(err, callout.ErrUnknown) || errors.Is(err, callout.ErrNoPredicate) {
		return TriggerNone, settings, requested, errors.Join(err, removeRequest(root))
	}
	open := err == nil
	kept := requested && req.Trigger == TriggerAutomatic
	switch {
	case requested && !open, kept && !settings.Automatic():
		return TriggerNone, settings, true, removeRequest(root)
	case requested && !kept:
		return TriggerRequest, settings, false, nil
	case !open:
		return TriggerNone, settings, false, nil
	case settings.Automatic():
		return TriggerAutomatic, settings, false, nil
	default:
		return TriggerNone, settings, false, nil
	}
}

// StatusFor is the record of an attempt from running to the version it
// installed, given the updater's result. One that failed or was held names the
// release it was for, if it got as far as knowing that. Run installs only a newer release,
// or an older one on a rollback request, so the versions tell them apart.
func StatusFor(at time.Time, running, installed string, err error) Status {
	st := Status{At: at.UTC(), From: running, To: installed, Outcome: OutcomeInstalled}
	switch {
	case err == nil && installed != "" && Newer(running, installed):
		st.Outcome = OutcomeReverted
	case err == nil:
	case errors.Is(err, ErrNotNewer):
		st.Outcome = OutcomeUpToDate
	case errors.Is(err, ErrRollbackRefused):
		st.Outcome = OutcomeRollbackRefused
	case errors.Is(err, ErrRunActive):
		st.Outcome = OutcomeRunActive
	case errors.Is(err, errNotBegun):
		st.Outcome = OutcomePackagesBusy
	case errors.Is(err, ErrRolledBack):
		st.Outcome = OutcomeRolledBack
	case errors.Is(err, ErrHeld):
		st.Outcome = OutcomeHeld
	default:
		st.Outcome = OutcomeFailed
	}
	if attempt, ok := errors.AsType[*attemptError](err); ok && (st.hasCause() || st.Outcome == OutcomeHeld) {
		st.To = attempt.to
	}
	if err != nil {
		st.Error = err.Error()
	}
	if st.hasCause() {
		st.Cause = causeOf(err)
		if inUse, ok := errors.AsType[*inUseError](err); ok {
			st.Process = inUse.pid
		}
	}
	return st
}

// outcomeLine is the line an install prints. held is the release an earlier
// rollback held back, which an administrator's install overrides.
func outcomeLine(running, installed, held string) string {
	switch {
	case Newer(running, installed):
		return fmt.Sprintf("Rolled back to %s.", installed)
	case held != "" && held == installed:
		return fmt.Sprintf("Updated to %s, overriding the rollback hold on it.", installed)
	default:
		return fmt.Sprintf("Updated to %s.", installed)
	}
}
