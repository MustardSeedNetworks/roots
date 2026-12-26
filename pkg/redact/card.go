// SPDX-License-Identifier: BUSL-1.1

package redact

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// digitRun matches a maximal run of digits joined by single spaces, tabs or
// dashes. isCardNumber decides whether the run holds a card number.
var digitRun = regexp.MustCompile(`\d(?:[ \t\-]?\d)*`)

// groupedRun matches digit groups joined by up to three separators of any
// kind a card is printed with: spaces, dots, slashes, ASCII and Unicode dashes.
// redactGroupedCards decides which of them are cards.
var groupedRun = regexp.MustCompile(`\d+(?:[ \t./\x{2010}-\x{2015}\-]{1,3}\d+)+`)

// cardGroupings are the group lengths a printed card uses, longest first:
// 4-4-4-4-3 (19 digits), 4-4-4 with a final 1-7 digits (13-19), Amex 4-6-5
// and Diners 4-6-4.
var cardGroupings = [][]int{{4, 4, 4, 4, 3}, {4, 4, 4, 1}, {4, 6, 5}, {4, 6, 4}}

// identifier matches what a random identifier looks like: a UUID with its version
// and variant, or 32, 40, 64 or 128 hexadecimal digits, as tokens, commits and
// checksums have. About one in a hundred holds digits that pass for a card number.
// A card number that together with other hexadecimal digits is exactly as long stays
// too: nothing tells it from a random identifier. One without a letter does not.
var identifier = regexp.MustCompile(`(?i)[\da-f]{8}-[\da-f]{4}-[1-8][\da-f]{3}-[89ab][\da-f]{3}-[\da-f]{12}` +
	`|[\da-f]{128}|[\da-f]{64}|[\da-f]{40}|[\da-f]{32}`)

func redactCards(s string) string {
	var b strings.Builder
	last := 0
	for _, at := range identifier.FindAllStringIndex(s, -1) {
		if standsAlone(s, at) && strings.ContainsAny(s[at[0]:at[1]], "abcdefABCDEF") {
			b.WriteString(redactCardsIn(s[last:at[0]]))
			b.WriteString(s[at[0]:at[1]])
			last = at[1]
		}
	}
	return b.String() + redactCardsIn(s[last:])
}

// standsAlone reports whether no letter or digit is next to s[at[0]:at[1]].
func standsAlone(s string, at []int) bool {
	before, _ := utf8.DecodeLastRuneInString(s[:at[0]])
	after, _ := utf8.DecodeRuneInString(s[at[1]:])
	return !unicode.In(before, unicode.L, unicode.N) && !unicode.In(after, unicode.L, unicode.N)
}

func redactCardsIn(s string) string {
	s = digitRun.ReplaceAllStringFunc(s, func(run string) string {
		if isCardNumber(run) {
			return Placeholder
		}
		return run
	})
	return groupedRun.ReplaceAllStringFunc(s, redactGroupedCards)
}

const (
	cardMinDigits = 13
	cardMaxDigits = 19
)

// Unix time at 2000-01-01 and at 2^31 seconds (2038-01-19), in seconds. A bare
// digit string is read as a timestamp when its length is 10 (seconds), 13
// (milliseconds), 16 (microseconds) or 19 (nanoseconds) and the value lands in
// that span. The upper bound is not 2100 on purpose: past about 2.2e9 seconds
// the scaled values start to overlap real card ranges (Mir 2200, Mastercard
// 2221, JCB 35, Visa 4), so a wider span would exempt unseparated cards.
const (
	epochLowSeconds  = 946_684_800
	epochHighSeconds = 2_147_483_648
)

// epochScale maps a digit count to the sub-second units per second.
var epochScale = map[int]uint64{10: 1, 13: 1e3, 16: 1e6, 19: 1e9}

// isCardNumber reports whether a maximal digit run contains a payment card
// number: any window of 13-19 consecutive digits with a valid Luhn checksum.
// Every window is tried, so digits adjacent to a card (a year, an ID prefix)
// cannot hide it, and the whole run is redacted when one window passes.
//
// The only exemption is for the run as a whole: one unseparated digit string
// that is a plausible timestamp (see epochScale) and has no Luhn-valid window
// shorter than itself. Luhn alone passes one random run in ten, so without it
// about one log timestamp in ten would be redacted. A shorter window inside an
// epoch-shaped run is never exempt, so a card cannot hide behind a prefix.
func isCardNumber(run string) bool {
	digits := make([]int, 0, len(run))
	for _, r := range run {
		if r >= '0' && r <= '9' {
			digits = append(digits, int(r-'0'))
		}
	}
	for size := cardMinDigits; size < min(cardMaxDigits+1, len(digits)); size++ {
		for start := 0; start+size <= len(digits); start++ {
			if luhnValid(digits[start : start+size]) {
				return true
			}
		}
	}
	if len(digits) < cardMinDigits || len(digits) > cardMaxDigits || !luhnValid(digits) {
		return false
	}
	return len(digits) != len(run) || !isPlausibleEpoch(run)
}

func isPlausibleEpoch(run string) bool {
	scale, ok := epochScale[len(run)]
	if !ok {
		return false
	}
	value, err := strconv.ParseUint(run, 10, 64)
	if err != nil {
		return false
	}
	seconds := value / scale
	return seconds >= epochLowSeconds && seconds < epochHighSeconds
}

func luhnValid(digits []int) bool {
	sum := 0
	for i, d := range slices.Backward(digits) {
		if (len(digits)-1-i)%2 == 1 {
			d *= 2
			d = d/10 + d%10
		}
		sum += d
	}
	return sum%10 == 0
}

// redactGroupedCards replaces each card in a run of digit groups: a sequence
// of groups shaped like a printed card (cardGroupings, the last group of the
// 4-4-4 shape 1-7 digits long), joined by one separator throughout, with a
// valid Luhn checksum. Requiring the card's shape keeps dotted OIDs, IP
// addresses and dates, which the wider separators would otherwise join.
func redactGroupedCards(run string) string {
	groups := digitGroup.FindAllStringIndex(run, -1)
	var b strings.Builder
	last := 0
	for i := 0; i < len(groups); {
		n := cardAt(run, groups, i)
		if n == 0 {
			i++
			continue
		}
		b.WriteString(run[last:groups[i][0]])
		b.WriteString(Placeholder)
		last = groups[i+n-1][1]
		i += n
	}
	b.WriteString(run[last:])
	return b.String()
}

var digitGroup = regexp.MustCompile(`\d+`)

// cardAt returns how many groups from i form a card, or 0.
func cardAt(run string, groups [][]int, i int) int {
	for _, shape := range cardGroupings {
		n := len(shape)
		if i+n > len(groups) || !shapeFits(groups[i:i+n], shape) {
			continue
		}
		sep := run[groups[i][1]:groups[i+1][0]]
		digits := make([]int, 0, cardMaxDigits)
		uniform := true
		for j, g := range groups[i : i+n] {
			if j > 0 && run[groups[i+j-1][1]:g[0]] != sep {
				uniform = false
				break
			}
			for _, r := range run[g[0]:g[1]] {
				digits = append(digits, int(r-'0'))
			}
		}
		if uniform && len(digits) >= cardMinDigits && luhnValid(digits) {
			return n
		}
	}
	return 0
}

// shapeFits reports whether the groups have the shape's lengths; a final 1 in
// the shape stands for a last group of 1-7 digits.
func shapeFits(groups [][]int, shape []int) bool {
	for j, g := range groups {
		length := g[1] - g[0]
		if j == len(shape)-1 && shape[j] == 1 {
			if length < 1 || length > 7 {
				return false
			}
			continue
		}
		if length != shape[j] {
			return false
		}
	}
	return true
}
