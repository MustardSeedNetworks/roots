// SPDX-License-Identifier: BUSL-1.1

package stopreason

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestReasonComesBackClean(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 25, 10, 0, 0, 7, time.UTC)
	for name, tt := range map[string]struct{ text, want string }{
		"as it is":           {"refused to start: Ä\r\nrun this\n", "refused to start: Ä\nrun this"},
		"empty lines":        {"one\n\n \r\ntwo", "one\ntwo"},
		"control characters": {"a\x1b[2Jb\x00c\td\u202ee", "a [2Jb c d e"},
		"too long":           {strings.Repeat("ä", maxText+1), strings.Repeat("ä", maxText-3) + "..."},
	} {
		got, err := decode(encode(Reason{At: at, Code: 1, Text: tt.text}))
		if err != nil || !got.At.Equal(at) || got.Code != 1 || got.Text != tt.want {
			t.Errorf("%s: %+v, %v; want %q", name, got, err, tt.want)
		}
	}
	// What is there may not come from encode.
	lines := []string{at.Format(time.RFC3339Nano), "1", "x\x1b]0;y\x07", strings.Repeat("z", 2*maxText)}
	got, err := decode(lines)
	if err != nil || strings.ContainsAny(got.Text, "\x1b\x07") || utf8.RuneCountInString(got.Text) > maxText {
		t.Errorf("a foreign value came back as %q, %v", got.Text, err)
	}
}

func TestReasonThatIsNone(t *testing.T) {
	t.Parallel()
	good := encode(Reason{At: time.Now(), Code: 1, Text: "x"})
	for name, lines := range map[string][]string{
		"empty": nil, "no text": good[:2],
		"no time": slices.Concat([]string{"x"}, good[1:]), "no code": {good[0], "-1", "x"},
	} {
		if got, err := decode(lines); err == nil || got != (Reason{}) {
			t.Errorf("%s: %+v, %v; want an error", name, got, err)
		}
	}
}

func TestReasonShowsLocalTime(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	want := at.Local().Format(time.DateTime) + ": why (exit code 1)"
	if got := (Reason{At: at, Code: 1, Text: "why"}).String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
