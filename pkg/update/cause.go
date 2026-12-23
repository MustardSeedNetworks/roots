// SPDX-License-Identifier: BUSL-1.1

package update

import "errors"

// Cause is why an update failed, for a product that has something of its own to say
// about it. The error's text can change; this does not.
type Cause string

const (
	// CauseStartLimit is a release that was still getting on with its start after
	// [StartLimit].
	CauseStartLimit Cause = "start_limit"
	// CauseStartSilent is one that was starting and did not get on.
	CauseStartSilent Cause = "start_silent"
	// CauseCutShort is an update that was cut off before the new release was on.
	CauseCutShort Cause = "cut_short"
	// CauseFailed is everything else.
	CauseFailed Cause = "failed"
)

// UnmarshalText takes a cause that only another release knows for [CauseFailed].
func (c *Cause) UnmarshalText(text []byte) error {
	switch *c = Cause(text); *c {
	case CauseStartLimit, CauseStartSilent, CauseCutShort:
	default:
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
	if undone, ok := errors.AsType[*undoneError](err); ok {
		return undone.cause
	}
	switch {
	case errors.Is(err, errStartLimit):
		return CauseStartLimit
	case errors.Is(err, errStartSilent):
		return CauseStartSilent
	default:
		return CauseFailed
	}
}
