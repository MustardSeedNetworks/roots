// SPDX-License-Identifier: BUSL-1.1

package heldfile

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestWait(t *testing.T) {
	inUse, other := errors.New("in use"), errors.New("no such file")
	held := func(err error) bool { return errors.Is(err, inUse) }
	until := func(end time.Duration, then error) func(time.Duration) error {
		return func(since time.Duration) error {
			if since < end {
				return inUse
			}
			return then
		}
	}
	for name, tt := range map[string]struct {
		change      func(since time.Duration) error
		want        error
		least, most time.Duration
	}{
		"nothing holds it":            {change: until(0, nil)},
		"another error":               {change: until(0, other), want: other},
		"let go in time":              {change: until(300*time.Millisecond, nil), least: 300 * time.Millisecond, most: 500 * time.Millisecond},
		"another error after a while": {change: until(300*time.Millisecond, other), want: other, least: 300 * time.Millisecond, most: 500 * time.Millisecond},
		"never let go":                {change: until(time.Hour, nil), want: inUse, least: Moment, most: Moment},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				began := time.Now()
				err := wait(Moment, func() error { return tt.change(time.Since(began)) }, held)
				if !errors.Is(err, tt.want) {
					t.Errorf("wait = %v, want %v", err, tt.want)
				}
				if took := time.Since(began); took < tt.least || took > tt.most {
					t.Errorf("took %s, want %s to %s", took, tt.least, tt.most)
				}
			})
		})
	}
}
