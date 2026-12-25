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

// maxText is how much of a reason is kept, in characters.
const maxText = 1000

// Reason is why a service stopped, and with which code. The zero value is none.
type Reason struct {
	At   time.Time
	Code uint32
	Text string
}

// String is the reason after its local time and before its code.
func (r Reason) String() string {
	return fmt.Sprintf("%s: %s (exit code %d)", r.At.Local().Format(time.DateTime), r.Text, r.Code)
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
	text = strings.Join(lines, "\n")
	if shown := []rune(text); len(shown) > maxText {
		return string(shown[:maxText-3]) + "..."
	}
	return text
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
