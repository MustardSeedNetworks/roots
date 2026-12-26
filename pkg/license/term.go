// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"fmt"
	"time"
)

// How many days before a paid license ends its warnings start.
const (
	endingDays = 30
	finalDays  = 7
)

// TermState says how close a paid license is to its end. It is the wire value
// products send to their UI and CLI.
type TermState string

const (
	// TermNone: no paid license is saved. A trial keeps its own count, see
	// [Manager.TrialDaysRemaining].
	TermNone TermState = "none"
	// TermActive: in force, with more than 30 days left or no end.
	TermActive TermState = "active"
	// TermEnding: 30 days or fewer are left.
	TermEnding TermState = "ending"
	// TermLastDays: 7 days or fewer are left.
	TermLastDays TermState = "last_days"
	// TermExpired: the end has passed and the license grants nothing.
	TermExpired TermState = "expired"
)

// Term is where a paid license stands in its term. Message and Hint are for
// the operator and are set from TermEnding on. What stays available after the
// end is the product's to say.
type Term struct {
	State TermState `json:"state"`
	// ExpiresAt is zero for a license without an end.
	ExpiresAt     time.Time `json:"expiresAt,omitzero"`
	DaysRemaining int       `json:"daysRemaining,omitempty"`
	Message       string    `json:"message,omitempty"`
	Hint          string    `json:"hint,omitempty"`
}

// Term reports the saved license's term as of now, so a daemon that runs for
// months sees each state arrive without a restart.
func (m *Manager) Term() Term {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.stateTrustedLocked() || m.state.IsTrialMode || m.state.DeviceHash != m.fingerprint.Hash() {
		return Term{State: TermNone}
	}
	return termAt(m.state.ExpiresAt, time.Now())
}

func termAt(expiresAt, now time.Time) Term {
	if expiresAt.IsZero() {
		return Term{State: TermActive}
	}
	if now.After(expiresAt) {
		r := rejectExpired(expiresAt)
		return Term{State: TermExpired, ExpiresAt: expiresAt, Message: r.Message, Hint: r.Hint()}
	}

	t := Term{State: TermActive, ExpiresAt: expiresAt, DaysRemaining: daysBetween(now, expiresAt)}
	switch {
	case t.DaysRemaining <= finalDays:
		t.State = TermLastDays
	case t.DaysRemaining <= endingDays:
		t.State = TermEnding
	default:
		return t
	}
	t.Message = fmt.Sprintf("The license ends on %s (UTC), in %s.",
		expiresAt.UTC().Format(time.DateOnly), inDays(t.DaysRemaining))
	t.Hint = ReasonExpired.Hint()
	return t
}

// inDays names a count from daysBetween, which rounds up: 1 is the last 24 hours.
func inDays(n int) string {
	if n == 1 {
		return "less than a day"
	}
	return fmt.Sprintf("%d days", n)
}

// TrialAvailable reports whether [Manager.StartTrial] would start a trial now,
// so a product offers one only to an operator who can have it. A license key,
// expired or not, and an earlier trial both rule it out, also once removed.
func (m *Manager) TrialAvailable() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadStatus.Usable() && m.state == nil && !m.removed
}
