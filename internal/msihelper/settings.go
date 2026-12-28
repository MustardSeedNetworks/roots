// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
)

// An upgrade removes the older version's service, and with it what an operator
// set on that. The steps here note it before anything is removed, and write it on
// the new service, or on the older one when the upgrade is undone. The older
// version never runs without its settings.

const (
	// environment is the setting that no package makes: one on a service is always
	// somebody's.
	environment = "Environment"
	// delayedStart makes an automatic service start some time after the computer.
	delayedStart = "DelayedAutostart"
	// recovery is what Windows does after a failure, such as to start the service again.
	recovery = "FailureActions"
)

// value is one as the registry has it, with its kind and nothing expanded.
type value struct {
	Kind uint32 `json:"kind"`
	Data []byte `json:"data"`
}

// settings leaves out what is absent, which is a setting too.
type settings map[string]value

func (s settings) equal(other settings) bool { return maps.EqualFunc(s, other, value.equal) }

func (s settings) delayed() bool { return s[delayedStart].number() != 0 }

func (v value) equal(other value) bool {
	return v.Kind == other.Kind && bytes.Equal(v.Data, other.Data)
}

// startType has Windows' own numbers.
type startType uint32

const (
	startAuto     startType = 2
	startDisabled startType = 4
)

// number is a REG_DWORD's, and 0 for anything else.
func (v value) number() uint32 {
	if len(v.Data) < 4 {
		return 0
	}
	return binary.LittleEndian.Uint32(v.Data)
}

// serviceState is what is set on a service, and whether it should run.
type serviceState struct {
	Settings settings  `json:"settings"`
	Start    startType `json:"start"`
	// Running is what [shouldRun] says.
	Running bool `json:"running"`
}

// neverStarted is Windows' exit code for a service that has not run since the
// computer started.
const neverStarted = 1077

// shouldRun is whether a service has to run after an upgrade. One that somebody
// stopped stays stopped, also one that starts with the computer. But one whose
// state cannot be read, that an upgrade has stopped for this, that
// ended with an error, or that waits for its delayed start would run by now. A failed
// upgrade that left the service stopped made a new one, so leftStopped says that.
func shouldRun(readable, stopped, updating, leftStopped bool, exitCode uint32, start startType) bool {
	switch {
	case !readable || !stopped || updating:
		return true
	case exitCode == neverStarted:
		return start == startAuto && !leftStopped
	}
	return exitCode != 0
}

// stage says how far an upgrade came with the notes.
type stage string

const (
	stageNoted    stage = "noted"
	stageRestored stage = "restored" // the older service has them again, unless it is made once more
	stageWritten  stage = "written"  // the new service has them, and has not been proven
	stageSettled  stage = "settled"  // the new version is proven, and all is as noted
)

// notes hold what the first try of an upgrade found, until one is finished.
type notes struct {
	serviceState
	Stage stage `json:"stage"`
	// Again says that this try found the notes of an earlier one.
	Again bool `json:"again,omitempty"`
}

// host is Windows, for one service. What a method changed is on the disk when it
// returns.
type host interface {
	// readNotes and service return nil for what is not there.
	readNotes() (*notes, error)
	writeNotes(n notes) error
	dropNotes() error
	// leaveStopped records until the computer starts again that the service, which
	// Windows has just made, is stopped on purpose. dropStopped forgets that.
	leaveStopped() error
	dropStopped() error
	service() (*serviceState, error)
	// apply makes the service's settings these and no others. A delayed start is only
	// written down: Windows itself hears of it from setStart.
	apply(s settings) error
	// setStart keeps the delay of a service that is not automatic for when somebody makes
	// it so again.
	setStart(s startType, delayed bool) error
	// start returns when the service runs.
	start() error
	// launch only starts it.
	launch() error
	// look says how the service is and what it says about its start.
	look() (seen, error)
	// command is what the service runs, and empty if there is no service.
	command() (string, error)
	// explain adds to why what is known about a start that failed.
	explain(why error) error
	// noteStart notes that the installer starts the service, and forgets what the service
	// said and recorded before.
	noteStart() error
	startNote() (*startNote, error)
	writeStartNote(n startNote) error
	dropStartNote() error
	// dataChanged is whether the service has begun to change its data since noteStart, in a
	// way that the older version may not be able to use.
	dataChanged() (bool, error)
	// stop returns when the service has stopped, and ends one that does not. It may
	// leave that one disabled, so that Windows does not start it again.
	stop() error
	// stopForUpgrade is stop for a service that Windows must not start again until its
	// start type is set. It may leave it disabled for that, which service does not show.
	stopForUpgrade(out io.Writer) error
	// heldOff is whether an upgrade has left it so.
	heldOff() (bool, error)
	// tidyHeldOff forgets that if somebody has set the start type since.
	tidyHeldOff() error
	// dropHeldOff forgets it, for a service that is removed.
	dropHeldOff() error
}

// keep notes the older service's state and stops it, before anything is removed.
func keep(h host, out io.Writer) error {
	// One of an earlier installation would have this one's undoing stop the older service.
	if err := h.dropStartNote(); err != nil {
		return fmt.Errorf("forget the last start of the service: %w", err)
	}
	if err := h.tidyHeldOff(); err != nil {
		return err
	}
	n, now, err := read(h)
	if err != nil {
		return err
	}
	again := n != nil
	switch {
	case now == nil && n == nil:
		return nil // a first install
	case now == nil: // an earlier try was cut off after the removal
		n.Stage = stageNoted
	default:
		n = merge(n, *now)
	}
	n.Again = again
	if err = h.writeNotes(*n); err != nil {
		return fmt.Errorf("note the settings of the service: %w", err)
	}
	_, _ = fmt.Fprintln(out, "Noted the settings of the service")
	if now == nil {
		return nil
	}
	held, err := h.heldOff()
	if err != nil {
		return err
	}
	if held {
		_, _ = fmt.Fprintln(out, "An upgrade has already disabled the service. It gets its start type back at the end")
	}
	if err = h.stopForUpgrade(out); err != nil {
		return fmt.Errorf("stop the service: %w", err)
	}
	return nil
}

// merge is what to note when an earlier try left n and the service is as now.
func merge(n *notes, now serviceState) *notes {
	had := false
	if n != nil {
		_, had = n.Settings[environment]
	}
	_, has := now.Settings[environment]
	// A service that was made once more has no environment. If none was noted either, the
	// two look the same: when a second undoing is cut off before it puts the settings
	// back, the package's own start type is then taken for the operator's.
	restored := n != nil && n.Stage == stageRestored && (has || !had)
	if n == nil || n.Stage == stageSettled || restored {
		return &notes{serviceState: now, Stage: stageNoted}
	}
	kept := *n
	if n.Stage == stageWritten {
		// The service has what was noted, and what somebody changed since. Whether it
		// runs says nothing yet, and one that ran before is automatic until [settle].
		kept.Settings = now.Settings
		if _, set := now.Settings[recovery]; !set && n.Running {
			kept.Settings = withFrom(now.Settings, recovery, n.Settings) // see [write]
		}
		if now.Start != startAuto || !n.Running {
			kept.Start = now.Start
		}
	} else {
		// An installer made the service without what was noted, or disabled it.
		kept.Settings = withEnvironmentOf(n.Settings, now.Settings)
	}
	kept.Stage = stageNoted
	return &kept
}

// withEnvironmentOf is noted with the environment that somebody set since, if any.
func withEnvironmentOf(noted, now settings) settings { return withFrom(noted, environment, now) }

// withFrom is s with the setting name of from, if that has it.
func withFrom(s settings, name string, from settings) settings {
	set, ok := from[name]
	if !ok {
		return s
	}
	merged := maps.Clone(s)
	if merged == nil {
		merged = settings{}
	}
	merged[name] = set
	return merged
}

// write sets what was noted on the new service, before it starts. One that did not run is
// not started, and has all of it at once. For the other one [settle] sets the start type,
// because a disabled service cannot be started, and the recovery: a restart that Windows
// has planned after a failure cannot be taken back, and could come while the installation
// is undone.
func write(h host, out io.Writer) error {
	n, now, err := read(h)
	if err != nil || n == nil {
		return err
	}
	if now == nil {
		return errors.New("there is no service to write the noted settings to")
	}
	first, start := n.Settings, n.Start
	if n.Running {
		first, start = maps.Clone(first), startAuto
		delete(first, recovery)
	}
	if err = h.apply(first); err != nil {
		return fmt.Errorf("write the noted settings to the service: %w", err)
	}
	if err = h.setStart(start, n.Settings.delayed()); err != nil {
		return fmt.Errorf("set how the service starts: %w", err)
	}
	if err = setStage(h, *n, stageWritten); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, "The service has its settings again")
	return nil
}

// settle sets on the new version's service, once it has proven itself, what [write] held
// back. One that did not run has all of it. Windows only knows that it has not run yet, so
// the next upgrade has to be told that somebody stopped it.
func settle(h host, out io.Writer) error {
	n, now, err := read(h)
	if err != nil || n == nil || n.Stage != stageWritten {
		return err
	}
	if now == nil {
		return errors.New("there is no service")
	}
	if n.Running {
		if err = h.apply(n.Settings); err != nil {
			return fmt.Errorf("set what Windows does after a failure of the service, as it was before: %w", err)
		}
		if err = h.setStart(n.Start, n.Settings.delayed()); err != nil {
			return fmt.Errorf("set how the service starts, as it was before: %w", err)
		}
	} else if err = h.leaveStopped(); err != nil {
		return fmt.Errorf("note that the service was stopped, or the next upgrade starts it: %w", err)
	}
	_, _ = fmt.Fprintln(out, "The service starts as before the upgrade")
	return setStage(h, *n, stageSettled)
}

// unwrite is for a failed upgrade: the service that had the settings goes.
func unwrite(h host, _ io.Writer) error {
	n, err := h.readNotes()
	if err != nil || n == nil {
		return err
	}
	return setStage(h, *n, stageNoted)
}

// undo puts the settings on the older service, which Windows has just made again
// without them, and starts it if it ran.
func undo(h host, out io.Writer) error { return putBack(h, out, false) }

// undoResumed is undo for an install that went on after one that was cut off. Windows
// undoes that one next, which makes the earlier version's service once more, so the
// notes that it left stay for it. Should Windows have nothing more to undo, the
// service is right all the same, and the next upgrade or removal drops the notes.
func undoResumed(h host, out io.Writer) error { return putBack(h, out, true) }

func putBack(h host, out io.Writer, resumed bool) error {
	now, err := h.service()
	if err != nil {
		return leaveOff(h, err)
	}
	if now == nil {
		return nil // there was no earlier version, or it is not back
	}
	n, err := h.readNotes()
	if err != nil {
		return leaveOff(h, err)
	}
	if n == nil || n.Stage == stageSettled {
		return nil
	}
	// This service does not have the settings, should the rest fail. The next
	// upgrade would take what is on it for the operator's.
	stageErr := setStage(h, *n, stageNoted)
	n.Settings = withEnvironmentOf(n.Settings, now.Settings)
	if missing := !now.Settings.equal(n.Settings); missing || !n.Running {
		if err = h.stop(); err == nil && missing {
			err = h.apply(n.Settings)
		}
		if err != nil {
			return leaveOff(h, errors.Join(err, stageErr))
		}
	}
	first := n.Start
	if n.Running {
		first = startAuto // a disabled service cannot be started
	}
	if err = h.setStart(first, n.Settings.delayed()); err != nil {
		return leaveOff(h, errors.Join(err, stageErr))
	}
	_, _ = fmt.Fprintln(out, "The earlier version's service has its settings again")
	if n.Running {
		err = startLikeBefore(h, *n)
	} else if err = h.leaveStopped(); err != nil {
		err = fmt.Errorf("note that the service was stopped, or the next upgrade starts it: %w", err)
	}
	// Whatever came of the start: the next upgrade would put them over what somebody
	// has changed since, to repair the service for example.
	if resumed && n.Again {
		_, _ = fmt.Fprintln(out, "The noted settings stay until the install that was cut off is undone too")
		n.Stage = stageNoted
		return errors.Join(err, stageErr, setStage(h, *n, stageRestored))
	}
	if dropErr := h.dropNotes(); dropErr != nil {
		err = errors.Join(err, fmt.Errorf("remove the noted settings: %w", dropErr), stageErr)
	}
	return err
}

// startLikeBefore starts the earlier version's service and then sets how it starts.
func startLikeBefore(h host, n notes) error {
	startErr, typeErr := h.start(), error(nil)
	if n.Start != startAuto {
		typeErr = h.setStart(n.Start, n.Settings.delayed())
	}
	if startErr != nil {
		startErr = fmt.Errorf("the earlier version's service is installed with its settings, but it is not running. "+
			"Start it by hand in the list of services: %w", startErr)
	}
	if typeErr != nil {
		typeErr = fmt.Errorf("the earlier version's service has its settings again, but not how it starts, "+
			"which was manual or disabled. Set that in the list of services: %w", typeErr)
	}
	return errors.Join(startErr, typeErr)
}

// leaveOff keeps the older version from running without its settings: it could use
// another data folder or address than the operator chose.
func leaveOff(h host, why error) error {
	why = fmt.Errorf("the earlier version is installed again, but the settings of its service could not be put back: %w", why)
	if err := errors.Join(h.setStart(startDisabled, false), h.stop()); err != nil {
		return fmt.Errorf("%w. Stop the service and disable it, so that it does not run without them, "+
			"and install the newer version again, which uses the noted settings. Doing that here failed: %w", why, err)
	}
	return fmt.Errorf("%w. The service is stopped and disabled, so that it does not run without them. "+
		"Install the newer version again, which uses the noted settings", why)
}

// forget is for the end of a good upgrade. Notes of a service that could not be
// settled stay, and the next upgrade settles it.
func forget(h host, out io.Writer) error {
	n, err := h.readNotes()
	if err != nil || n == nil {
		return err
	}
	if n.Stage != stageSettled {
		_, _ = fmt.Fprintln(out, "The noted settings stay for the next upgrade")
		return nil
	}
	if n.Running {
		err = h.dropStopped()
	}
	return errors.Join(err, h.dropNotes())
}

// discard is for the removal of the product.
func discard(h host, _ io.Writer) error {
	return errors.Join(h.dropStopped(), h.dropHeldOff(), h.dropStartNote(), h.dropNotes())
}

func read(h host) (n *notes, now *serviceState, err error) {
	if n, err = h.readNotes(); err != nil {
		return nil, nil, fmt.Errorf("read the noted settings of the service: %w", err)
	}
	if now, err = h.service(); err != nil {
		return nil, nil, fmt.Errorf("read the settings of the service: %w", err)
	}
	return n, now, nil
}

func setStage(h host, n notes, to stage) error {
	if n.Stage == to {
		return nil
	}
	n.Stage = to
	if err := h.writeNotes(n); err != nil {
		return fmt.Errorf("note how far the upgrade came: %w", err)
	}
	return nil
}
