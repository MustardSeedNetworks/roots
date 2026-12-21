// SPDX-License-Identifier: BUSL-1.1

package redact

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// minRemovedLen is the shortest removed value JSON reports. A shorter one
// ("on", "1") would rewrite unrelated words when the caller scrubs free text
// of it with [Values]; it is still removed from the document by key.
const minRemovedLen = 4

// JSON returns the JSON document data with every string under a secret key
// replaced by [Placeholder] and every other string passed through
// [Redactor.String] (a number under a secret key is replaced too), together
// with the values it replaced by key, sorted and
// without repeats, so free text elsewhere (a log tail) can be scrubbed of the
// same strings with [Values].
//
// secret is the product's key policy, applied to each object key and
// inherited by the arrays and objects under it; nil uses the redactor's own
// vocabulary ([Redactor.Key] and its value-key names). A policy that reports
// every key secret removes every string, for a file whose fields are all
// credentials. An unset value (an empty string or null) stays unset:
// a placeholder there would claim a credential exists where none does.
// Numbers keep their exact text, and the output is indented.
func (r *Redactor) JSON(data []byte, secret func(key string) bool) ([]byte, []string, error) {
	if secret == nil {
		secret = r.valueKey
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var doc any
	if err := decoder.Decode(&doc); err != nil {
		return nil, nil, fmt.Errorf("redact: decode JSON: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("redact: decode JSON: data after the document")
	}
	var removed []string
	doc = r.walkJSON(doc, false, secret, &removed)
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(doc); err != nil {
		return nil, nil, fmt.Errorf("redact: encode JSON: %w", err)
	}
	slices.Sort(removed)
	return out.Bytes(), slices.Compact(removed), nil
}

func (r *Redactor) walkJSON(v any, underSecret bool, secret func(string) bool, removed *[]string) any {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			t[k] = r.walkJSON(child, underSecret || secret(k), secret, removed)
		}
		return t
	case []any:
		for i, child := range t {
			t[i] = r.walkJSON(child, underSecret, secret, removed)
		}
		return t
	case string:
		switch {
		case t == "":
			return t
		case underSecret:
			remove(removed, t)
			return Placeholder
		default:
			return r.String(t)
		}
	case json.Number:
		if underSecret {
			remove(removed, t.String())
			return Placeholder
		}
		return t
	default:
		return v
	}
}

func remove(removed *[]string, value string) {
	if len(value) >= minRemovedLen {
		*removed = append(*removed, value)
	}
}
