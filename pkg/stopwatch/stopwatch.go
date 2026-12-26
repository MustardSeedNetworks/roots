// SPDX-License-Identifier: BUSL-1.1

// Package stopwatch measures times that can be shorter than about 20
// milliseconds, such as a round trip on the same network. On Windows with an
// Intel or AMD processor, Go's clock moves only with the system's tick, half a
// millisecond or more, so a short time reads as zero there. This package reads
// the precise counter instead. On other systems it is Go's own clock.
//
// It is no replacement for [time.Now]: use that for dates, time limits and
// intervals.
package stopwatch

import "time"

// Watch is a running measurement, begun by [Start].
type Watch struct{ began instant }

// Start begins a measurement. Have everything ready before it, as looking up a
// name or an adapter can take longer than what is measured.
func Start() Watch { return Watch{began: now()} }

// Elapsed is the time since Start.
func (w Watch) Elapsed() time.Duration { return now().since(w.began) }
