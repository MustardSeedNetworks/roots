// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"testing"
	"time"
)

func TestTermWarnsBeforeTheEnd(t *testing.T) {
	t.Parallel()
	end := time.Date(2027, 1, 22, 3, 0, 0, 0, time.UTC)
	const renew = "To renew, contact Mustard Seed Networks, then enter the new key here."

	tests := []struct {
		name    string
		left    time.Duration
		state   TermState
		days    int
		message string
	}{
		{"31 days", 31 * day, TermActive, 31, ""},
		{"a second over 30 days", 30*day + time.Second, TermActive, 31, ""},
		{"30 days", 30 * day, TermEnding, 30, "The license ends on 2027-01-22 (UTC), in 30 days."},
		{"8 days", 8 * day, TermEnding, 8, "The license ends on 2027-01-22 (UTC), in 8 days."},
		{"7 days", 7 * day, TermLastDays, 7, "The license ends on 2027-01-22 (UTC), in 7 days."},
		{"1 day", day, TermLastDays, 1, "The license ends on 2027-01-22 (UTC), in less than a day."},
		{"the last second", time.Second, TermLastDays, 1, "The license ends on 2027-01-22 (UTC), in less than a day."},
		{"a second after", -time.Second, TermExpired, 0, "The license expired on 2027-01-22 (UTC)."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hint := renew
			if tc.message == "" {
				hint = ""
			}
			want := Term{State: tc.state, ExpiresAt: end, DaysRemaining: tc.days, Message: tc.message, Hint: hint}
			if got := termAt(end, end.Add(-tc.left)); got != want {
				t.Errorf("termAt = %+v, want %+v", got, want)
			}
		})
	}
	if got := termAt(time.Time{}, end); got != (Term{State: TermActive}) {
		t.Errorf("a license without an end = %+v", got)
	}
}
