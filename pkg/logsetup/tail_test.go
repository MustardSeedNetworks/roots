// SPDX-License-Identifier: BUSL-1.1

package logsetup_test

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/logsetup"
)

func TestTailKeepsTheLastWholeLines(t *testing.T) {
	t.Parallel()
	var tail logsetup.Tail
	const lines = 60_000
	for i := range lines {
		if _, err := fmt.Fprintf(&tail, "line %d of a log that is longer than the limit\n", i); err != nil {
			t.Fatal(err)
		}
	}
	got := tail.Bytes()
	if len(got) > logsetup.TailLimit || len(got) < logsetup.TailLimit/2 {
		t.Fatalf("kept %d bytes, want up to %d", len(got), logsetup.TailLimit)
	}
	if !bytes.HasPrefix(got, []byte("line ")) {
		t.Errorf("starts mid-line: %q", got[:20])
	}
	if want := fmt.Sprintf("line %d of a log that is longer than the limit\n", lines-1); !bytes.HasSuffix(got, []byte(want)) {
		t.Errorf("ends %q, want the last line", got[len(got)-60:])
	}
}

func TestTailHandsOutACopy(t *testing.T) {
	t.Parallel()
	var tail logsetup.Tail
	if got := tail.Bytes(); len(got) != 0 {
		t.Errorf("an unused tail holds %q", got)
	}
	_, _ = tail.Write([]byte("one\n"))
	copy(tail.Bytes(), "two")
	if got := string(tail.Bytes()); got != "one\n" {
		t.Errorf("kept %q", got)
	}
}
