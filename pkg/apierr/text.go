// SPDX-License-Identifier: BUSL-1.1

package apierr

import (
	"math"
	"reflect"
)

// Text names what a failure says, so that a client can word it in the reader's
// language: a code for the cause and the figures and names that belong in the
// sentence. This package does not interpret it; each product keeps its own
// codes and texts beside the ones pkg/apierr/classify declares.
//
// Message and Hint stay in English and are always sent. A client that has no
// text for the code shows those.
type Text struct {
	// Code names the cause, not a sentence, so the wording can change and the
	// code stays.
	Code   string `json:"code"`
	Values Values `json:"values,omitempty"`
}

// Values are the named parts of a [Text]: strings and finite numbers only, and
// never a raw system error, a secret or a path that Message does not name. A
// number stays a number, so each language can write it its own way. A string can
// come from another device: it is sent as it is, and whoever shows it escapes it.
type Values map[string]any

// WithText returns a copy of e that also names its text by code.
func (e *Error) WithText(code string, values Values) *Error {
	c := *e
	c.Text = &Text{Code: code, Values: values}
	return &c
}

// wire is t as it is sent, or nil when it cannot be: without a code, or with a
// value of another kind. A text with a gap would read worse than the message.
func (t *Text) wire() *Text {
	if t == nil || t.Code == "" {
		return nil
	}
	values := make(Values, len(t.Values))
	for name, value := range t.Values {
		v := reflect.ValueOf(value)
		switch {
		case v.Kind() == reflect.String:
			values[name] = truncate(v.String(), maxDetailReason)
		case v.CanInt():
			values[name] = v.Int()
		case v.CanUint():
			values[name] = v.Uint()
		case v.CanFloat() && !math.IsNaN(v.Float()) && !math.IsInf(v.Float(), 0):
			values[name] = v.Float()
		default:
			return nil
		}
	}
	return &Text{Code: t.Code, Values: values}
}
