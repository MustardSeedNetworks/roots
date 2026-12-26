// SPDX-License-Identifier: BUSL-1.1

// Package flush puts what was written on the disk, unless a test has turned that off.
// [os.File.Sync] is F_FULLFSYNC on macOS, where a plain fsync stops at the drive's
// cache, and FlushFileBuffers on Windows.
package flush

import (
	"os"
	"sync/atomic"
)

var off atomic.Bool

// File flushes file, or a directory's names if it is one.
func File(file *os.File) error {
	if off.Load() {
		return nil
	}
	return file.Sync()
}

// Off reports whether a test has turned flushing off.
func Off() bool { return off.Load() }

// Skip turns flushing off until restore is called. It is for tests of what the callers do,
// of which there are many, and not for one of what is on the disk after a power cut. No
// other test may run meanwhile.
func Skip() (restore func()) {
	off.Store(true)
	return func() { off.Store(false) }
}
