// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"slices"
)

// Cause is why an update failed, for a product that has something of its own to say
// about it. The error's text can change; this does not.
type Cause string

const (
	// CauseStartLimit is a release that was still getting on with its start after
	// [StartLimit].
	CauseStartLimit Cause = "start_limit"
	// CauseStartSilent is one that was starting and did not get on.
	CauseStartSilent Cause = "start_silent"
	// CauseCutShort is an update that was cut off before the new release was on, also twice
	// before the installation began, after which it has to be asked for again, or one
	// that Windows did not install because it first undid an earlier one that was cut off.
	CauseCutShort Cause = "cut_short"
	// CauseNoRoom is one that refused to change the data, because undoing that would
	// not have fitted on the disk.
	CauseNoRoom Cause = "no_room"
	// CauseNoDataRoom is one that refused because the data are on a disk of their own, and
	// that has no room for the change.
	CauseNoDataRoom Cause = "no_data_room"
	// CauseInUse is one that changed no data, because another copy of the product was
	// running, which somebody started by hand. It holds no release back.
	CauseInUse Cause = "in_use"
	// CausePackagesBusy is one that was not begun, and was given up after a day, because
	// other programs kept changing packages.
	CausePackagesBusy Cause = "packages_busy"
	// CauseFailed is everything else.
	CauseFailed Cause = "failed"
)

// Causes are all of them, so that a product's test can hold what it documents and
// shows against the list.
func Causes() []Cause {
	return []Cause{
		CauseStartLimit, CauseStartSilent, CauseCutShort, CauseNoRoom, CauseNoDataRoom, CauseInUse, CausePackagesBusy, CauseFailed,
	}
}

// UnmarshalText takes a cause that only another release knows for [CauseFailed].
func (c *Cause) UnmarshalText(text []byte) error {
	if *c = Cause(text); !slices.Contains(Causes(), *c) {
		*c = CauseFailed
	}
	return nil
}

// undoneError is why an update is undone. What goes wrong while it is undone can
// have a cause of its own, which is not the update's.
type undoneError struct {
	error

	cause Cause
}

func (e *undoneError) Unwrap() error { return e.error }

// attemptError is the failure of an attempt to install the release to.
type attemptError struct {
	error

	to string
}

func (e *attemptError) Unwrap() error { return e.error }

func causeOf(err error) Cause {
	// An undoing that waits for that copy also has the cause of the update it undoes.
	if _, ok := errors.AsType[*inUseError](err); ok {
		return CauseInUse
	}
	if undone, ok := errors.AsType[*undoneError](err); ok {
		return undone.cause
	}
	if refused, ok := errors.AsType[*NoRoomError](err); ok {
		if refused.onData {
			return CauseNoDataRoom
		}
		return CauseNoRoom
	}
	switch {
	case errors.Is(err, errStartLimit):
		return CauseStartLimit
	case errors.Is(err, errStartSilent):
		return CauseStartSilent
	case errors.Is(err, errEarlierUndone), errors.Is(err, errTooManyTries):
		return CauseCutShort
	case errors.Is(err, errPackagesTooLong):
		return CausePackagesBusy
	default:
		return CauseFailed
	}
}
