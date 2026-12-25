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
	} {
		got, err := decode(encode(Reason{At: at, Code: 1, Text: tt.text}))
		if err != nil || !got.At.Equal(at) || got.Code != 1 || got.Text != tt.want {
			t.Errorf("%s: %+v, %v; want %q", name, got, err, tt.want)
		}
	}
	// What is there may not come from encode.
	got, err := decode([]string{at.Format(time.RFC3339Nano), "1", "x\x1b]0;y\x07"})
	if err != nil || strings.ContainsAny(got.Text, "\x1b\x07") {
		t.Errorf("a foreign value came back as %q, %v", got.Text, err)
	}
}

func TestTextKeepsTheWholeAdvice(t *testing.T) {
	t.Parallel()
	path := `C:\` + strings.Repeat(`a long name\`, 120)
	advice := "Run this: icacls '" + path + "' /reset /L"
	for name, tt := range map[string]struct {
		cause, advice string
		most          int
	}{
		"short":            {"the cause", "do this", 17},
		"no advice":        {strings.Repeat("ä", 2*maxText), "", maxText},
		"a long cause":     {strings.Repeat("ä", 2*maxText), "do this", maxText + 1},
		"a very long path": {path + " is not private", advice, minCause + 1 + len(advice)},
	} {
		got := Text(tt.cause, tt.advice)
		if !strings.HasSuffix(got, tt.advice) || !strings.HasPrefix(got, tt.cause[:min(len(tt.cause), minCause-4)]) {
			t.Errorf("%s: %q, want the start of the cause and the whole advice", name, got)
		}
		if count := utf8.RuneCountInString(got); count != tt.most {
			t.Errorf("%s: %d characters, want %d", name, count, tt.most)
		}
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
	local := at.Local().Format(time.DateTime)
	for code, want := range map[uint32]string{0: local + ": why", 1: local + ", exit code 1: why"} {
		if got := (Reason{At: at, Code: code, Text: "why"}).String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}
