// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package stopwatch

import "time"

type instant time.Time

func now() instant { return instant(time.Now()) }

func (i instant) since(began instant) time.Duration { return time.Time(i).Sub(time.Time(began)) }
