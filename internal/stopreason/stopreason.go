// SPDX-License-Identifier: BUSL-1.1

// Package stopreason keeps why a Windows service last stopped by itself, under
// the service's own key in the registry. The Application event log says it too,
// but every local user can write there under any name, and what is kept here is
// shown to administrators by our own commands.
package stopreason

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	// maxText is how long a reason may be, in characters. Advice is kept whole even
	// if it is longer, since half a command helps nobody.
	maxText = 1000
	// minCause is how much of the cause stays beside long advice.
	minCause = 200
)

// Reason is why a service stopped, and with which code of its own. The zero value is
// none.
type Reason struct {
	At   time.Time
	Code uint32
	Text string
}

// String is the reason after its local time and its code.
func (r Reason) String() string {
	at := r.At.Local().Format(time.DateTime)
	if r.Code == 0 {
		return at + ": " + r.Text
	}
	return fmt.Sprintf("%s, exit code %d: %s", at, r.Code, r.Text)
}

// Text is a cause with the advice for it in the lines below. A long cause is
// shortened.
func Text(cause, advice string) string {
	cause, advice = clean(cause), clean(advice)
	room := max(minCause, maxText-len([]rune(advice)))
	if shown := []rune(cause); len(shown) > room {
		cause = string(shown[:room-3]) + "..."
	}
	return strings.TrimSpace(cause + "\n" + advice)
}

// clean is text without empty lines, and with nothing in it that a terminal does
// not print.
func clean(text string) string {
	var lines []string
	for line := range strings.Lines(text) {
		line = strings.TrimRight(strings.Map(func(r rune) rune {
			if unicode.IsPrint(r) {
				return r
			}
			return ' '
		}, line), " ")
		if line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// encode is r as the lines of one registry value, so that it is never half
// written.
func encode(r Reason) []string {
	head := []string{r.At.UTC().Format(time.RFC3339Nano), strconv.FormatUint(uint64(r.Code), 10)}
	return append(head, strings.Split(clean(r.Text), "\n")...)
}

func decode(lines []string) (Reason, error) {
	if len(lines) < 3 {
		return Reason{}, errors.New("the kept reason is incomplete")
	}
	at, err := time.Parse(time.RFC3339Nano, lines[0])
	if err != nil {
		return Reason{}, err
	}
	code, err := strconv.ParseUint(lines[1], 10, 32)
	if err != nil {
		return Reason{}, err
	}
	return Reason{At: at, Code: uint32(code), Text: clean(strings.Join(lines[2:], "\n"))}, nil
}
