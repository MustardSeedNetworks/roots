// SPDX-License-Identifier: BUSL-1.1

package redact

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
)

// measureWords in a name make a number under it a setting, not a credential:
// tokenTTL, passwordMinLength.
var measureWords = []string{
	"ttl", "min", "max", "minimum", "maximum", "length", "len", "size", "bytes", "bits", "count", "limit",
	"timeout", "interval", "lifetime", "age", "expiry", "seconds", "minutes", "hours", "days", "ms",
	"attempts", "retries", "iterations", "version",
}

// Document removes the secrets, as [Values] does, and then what [Redactor.String]
// removes from text. A JSON document stays one, laid out as it was: it is
// redacted value by value, each judged by the name it stands under. A number
// under a credential's name becomes a [Placeholder] in quotes, unless the name
// is that of a measure, and so does a whole list of numbers that are a secret's
// bytes.
func (r *Redactor) Document(text string, secrets []string) string {
	redacted, isJSON := r.document(text, secrets)
	if !isJSON {
		return r.String(Values(text, secrets))
	}
	// A secret that spans several values is still there. Losing it counts for more
	// than leaving the document whole.
	return Values(redacted, secrets)
}

// document returns false for text that is not one JSON object or array.
func (r *Redactor) document(text string, secrets []string) (string, bool) {
	start := strings.TrimLeft(text, " \t\r\n")
	if start == "" || start[0] != '{' && start[0] != '[' {
		return "", false
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var out strings.Builder
	// names holds, for each open object or array, the name its values stand
	// under.
	names := []string{""}
	inObject := []bool{false}
	atName := false
	last := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			out.WriteString(text[last:])
			return out.String(), len(names) == 1
		}
		if err != nil || len(names) == 1 && last > 0 {
			return "", false
		}
		end := int(decoder.InputOffset())
		written := strings.TrimLeft(text[last:end], " \t\r\n,:")
		out.WriteString(text[last : end-len(written)])
		last = end
		top := len(names) - 1
		switch t := token.(type) {
		case json.Delim:
			if list := numberList(text[end-len(written):]); Values(list, secrets) == Placeholder {
				for err == nil && token != json.Delim(']') {
					token, err = decoder.Token()
				}
				if err != nil {
					return "", false
				}
				out.WriteString(quoted("", Placeholder, ""))
				last = int(decoder.InputOffset())
				atName = inObject[top]
				continue
			}
			out.WriteString(written)
			if t == '}' || t == ']' {
				names, inObject = names[:top], inObject[:top]
				atName = inObject[top-1]
				continue
			}
			name := names[top]
			if t == '{' {
				name = ""
			}
			names, inObject = append(names, name), append(inObject, t == '{')
			atName = t == '{'
			continue
		case string:
			if atName {
				names[top] = t
				atName = false
				out.WriteString(quoted(t, r.String(Values(t, secrets)), written))
				continue
			}
			out.WriteString(quoted(t, r.documentString(names[top], t, secrets), written))
		case json.Number:
			out.WriteString(quoted(written, r.documentNumber(names[top], written, secrets), written))
		default:
			out.WriteString(written)
		}
		atName = inObject[top]
	}
}

// numberList returns the list of numbers that text starts with, without white
// space, or "" if it starts with anything else.
func numberList(text string) string {
	if text[0] != '[' {
		return ""
	}
	end := strings.IndexFunc(text[1:], func(c rune) bool { return !strings.ContainsRune("0123456789, \t\r\n", c) }) + 1
	if end == 0 || text[end] != ']' {
		return ""
	}
	return strings.Join(strings.Fields(text[:end+1]), "")
}

func (r *Redactor) documentString(name, value string, secrets []string) string {
	if value != "" && r.credentialName(name, 0, len(name)) {
		return Placeholder
	}
	return r.String(Values(value, secrets))
}

func (r *Redactor) documentNumber(name, value string, secrets []string) string {
	isMeasure := slices.ContainsFunc(splitWords(name), func(word string) bool {
		return slices.Contains(measureWords, word)
	})
	if !isMeasure && r.credentialName(name, 0, len(name)) {
		return Placeholder
	}
	return r.String(Values(value, secrets))
}

// quoted returns after as a JSON string, or the value as it was written if
// nothing was removed from it.
func quoted(before, after, written string) string {
	if before == after {
		return written
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// A string always encodes.
	_ = encoder.Encode(after)
	return strings.TrimSuffix(out.String(), "\n")
}
