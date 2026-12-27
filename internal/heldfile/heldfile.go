// SPDX-License-Identifier: BUSL-1.1

// Package heldfile waits for a file that something else has open. Windows refuses to
// replace, move or remove one for as long as that lasts; Unix never does.
package heldfile

import "time"

// Moment is how long the saving of a file waits: longer than a reader takes, and short
// enough for whoever waits for the answer.
const Moment = 2 * time.Second

const (
	firstPause   = 5 * time.Millisecond
	longestPause = 200 * time.Millisecond
)

// Wait makes change, and makes it again while the file it changes is held, for up to
// limit. Any other error, and the last one, is returned as it is.
func Wait(limit time.Duration, change func() error) error {
	return wait(limit, change, Held)
}

func wait(limit time.Duration, change func() error, held func(error) bool) error {
	deadline := time.Now().Add(limit)
	for pause := firstPause; ; pause = min(2*pause, longestPause) {
		err := change()
		left := time.Until(deadline)
		if !held(err) || left <= 0 {
			return err
		}
		time.Sleep(min(pause, left))
	}
}
