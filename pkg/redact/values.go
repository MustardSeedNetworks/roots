// SPDX-License-Identifier: BUSL-1.1

package redact

import (
	"cmp"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// minSubstringSecretLen is the shortest secret removed wherever it appears. A
// shorter one ("abc") is removed only where it stands as a whole token, so it
// does not shred every word that happens to contain it.
const minSubstringSecretLen = 4

// minEncodedLen is the shortest value taken for an encoding of a secret that is
// bytes. A shorter one that happens to decode is an ordinary word.
const minEncodedLen = 16

type secretForm struct {
	text      string
	wholeWord bool
}

// formIndex finds the forms that can start at a byte of the text without trying
// every one. A form of a longer secret is found by its first four bytes, one of
// a secret under [minSubstringSecretLen] by its first.
type formIndex struct {
	long  map[string][]secretForm
	short map[byte][]secretForm
}

// Values removes every known secret value from text, in every form error text
// and logs quote it: verbatim, Go-quoted (%q), JSON-escaped, and URL query- and
// path-escaped; [Encodings] has the rarer ones. It is exact where [String]
// guesses: a community string that looks like an ordinary word is removed by
// value, not by shape.
//
// Text is scanned once, trying the longest form first at each position, so a
// short secret inside a longer one cannot cut it and leave the rest, and a
// placeholder already written is never matched again.
func Values(text string, secrets []string) string {
	index := indexForms(secrets)
	if len(index.long) == 0 && len(index.short) == 0 {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); {
		if form, ok := index.at(text, i); ok {
			b.WriteString(Placeholder)
			i += len(form)
			continue
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

// indexForms indexes every form of every secret, longest first.
func indexForms(secrets []string) formIndex {
	index := formIndex{long: map[string][]secretForm{}, short: map[byte][]secretForm{}}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		wholeWord := len(secret) < minSubstringSecretLen
		for _, form := range textForms(secret) {
			if len(form) < minSubstringSecretLen {
				index.short[form[0]] = append(index.short[form[0]], secretForm{form, wholeWord})
				continue
			}
			first := form[:minSubstringSecretLen]
			index.long[first] = append(index.long[first], secretForm{form, wholeWord})
		}
	}
	for first, forms := range index.long {
		index.long[first] = longestFirst(forms)
	}
	for first, forms := range index.short {
		index.short[first] = longestFirst(forms)
	}
	return index
}

func longestFirst(forms []secretForm) []secretForm {
	slices.SortFunc(forms, func(a, b secretForm) int {
		return cmp.Or(len(b.text)-len(a.text), strings.Compare(a.text, b.text))
	})
	return slices.Compact(forms)
}

// at returns the longest form that starts at text[i] and, for a short secret,
// stands there as a whole token.
func (x formIndex) at(text string, i int) (string, bool) {
	if len(text)-i >= minSubstringSecretLen {
		if form, ok := formAt(text, i, x.long[text[i:i+minSubstringSecretLen]]); ok {
			return form, true
		}
	}
	return formAt(text, i, x.short[text[i]])
}

func formAt(text string, i int, forms []secretForm) (string, bool) {
	for _, form := range forms {
		if !strings.HasPrefix(text[i:], form.text) {
			continue
		}
		end := i + len(form.text)
		if form.wholeWord && ((i > 0 && isWordByte(text[i-1])) || (end < len(text) && isWordByte(text[end]))) {
			continue
		}
		return form.text, true
	}
	return "", false
}

func isWordByte(c byte) bool {
	return c == '_' || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// Encodings returns secret and the ways to write it as bytes: base64 with either
// alphabet, hexadecimal, and lists of numbers. For a secret that is itself base64
// or hexadecimal it adds the bytes behind it, written in the same ways. A caller
// that must find a secret however it was logged gives them all to [Values]; for
// text that is scrubbed line by line they cost too much.
func Encodings(secret string) []string {
	encodings := []string{secret}
	if len(secret) >= minSubstringSecretLen {
		encodings = append(encodings, byteForms([]byte(secret))...)
	}
	for _, raw := range decodings(secret) {
		encodings = append(append(encodings, string(raw)), byteForms(raw)...)
	}
	return encodings
}

func textForms(secret string) []string {
	quoted := strconv.Quote(secret)
	forms := []string{secret, quoted[1 : len(quoted)-1], url.QueryEscape(secret), url.PathEscape(secret)}
	// Marshal writes U+FFFD for bytes that are not text, which would match any
	// other such value.
	if encoded, err := json.Marshal(secret); err == nil && utf8.ValidString(secret) {
		forms = append(forms, string(encoded[1:len(encoded)-1]))
	}
	return forms
}

// byteForms are the ways to write a value that is bytes. A list of numbers keeps
// its brackets, so that it is not found inside a longer one.
func byteForms(raw []byte) []string {
	numbers := fmt.Sprintf("%d", raw)
	forms := []string{
		numbers, strings.ReplaceAll(numbers, " ", ","), strings.ReplaceAll(numbers, " ", ", "),
		strings.TrimPrefix(fmt.Sprintf("%#v", raw), "[]byte"),
		fmt.Sprintf("%x", raw), fmt.Sprintf("%X", raw), fmt.Sprintf("% x", raw), fmt.Sprintf("% X", raw),
		strings.ReplaceAll(fmt.Sprintf("% x", raw), " ", ":"), strings.ReplaceAll(fmt.Sprintf("% X", raw), " ", ":"),
	}
	for _, encoding := range base64Encodings {
		forms = append(forms, encoding.EncodeToString(raw))
	}
	return forms
}

var base64Encodings = []*base64.Encoding{
	base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding,
}

// decodings returns the bytes that secret may be an encoding of.
func decodings(secret string) [][]byte {
	if len(secret) < minEncodedLen {
		return nil
	}
	var decoded [][]byte
	if raw, err := hex.DecodeString(secret); err == nil {
		decoded = append(decoded, raw)
	}
	for _, encoding := range base64Encodings {
		if raw, err := encoding.DecodeString(secret); err == nil {
			decoded = append(decoded, raw)
			break
		}
	}
	return decoded
}
