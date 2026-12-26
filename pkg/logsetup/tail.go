// SPDX-License-Identifier: BUSL-1.1

package logsetup

import (
	"bytes"
	"sync"
)

// TailLimit is how much of the log a [Tail] keeps: a few thousand lines.
const TailLimit = 1 << 20

// Tail keeps the end of the process's own log in memory, for a support bundle that
// the daemon collects: its service account cannot read the system journal. It holds
// the last whole lines written to it, up to TailLimit bytes. Place it behind the
// redactor, beside the real log output. The zero value is ready to use.
type Tail struct {
	mu   sync.Mutex
	data []byte
}

// Write never fails, so it cannot stop the output it sits beside.
func (t *Tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	// Trimming only past twice the limit keeps the copy rare.
	if len(t.data) > 2*TailLimit {
		t.data = bytes.Clone(t.trimmed())
	}
	return len(p), nil
}

// Bytes is a copy of what is kept.
func (t *Tail) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return bytes.Clone(t.trimmed())
}

// trimmed is the end of the data, starting at a line. Callers hold mu.
func (t *Tail) trimmed() []byte {
	if len(t.data) <= TailLimit {
		return t.data
	}
	end := t.data[len(t.data)-TailLimit:]
	if _, whole, found := bytes.Cut(end, []byte("\n")); found {
		return whole
	}
	return end
}
