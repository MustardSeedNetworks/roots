// SPDX-License-Identifier: BUSL-1.1

package apierr

import (
	"errors"
	"fmt"
	"math"
	"reflect"

	"github.com/MustardSeedNetworks/roots/pkg/csrf"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver/route"
)

// The text codes this package sets itself: for a failure that is not an *Error
// and for what the shared request layer refuses.
const (
	// TextInternalFault and TextCSRFUnavailable have the value "request", the
	// request ID their hint names.
	TextInternalFault    = "internal_fault"
	TextMethodNotAllowed = route.CodeMethodNotAllowed
	TextOriginRefused    = route.CodeCORSRefused
	TextCSRFUnavailable  = csrf.CodeUnavailable
	TextCSRFMissing      = csrf.CodeMissing
	TextCSRFExpired      = csrf.CodeExpired
	TextCSRFInvalid      = csrf.CodeInvalid
	// TextMoreFindings is the last [Detail] of a list that was cut. Its value
	// "count", a number, is how many are missing.
	TextMoreFindings = "more_findings"
)

// TextCodes returns every text code this package sets, so a product's test can
// hold its texts against them. Those for the operating system's errors are in
// pkg/apierr/classify.
func TextCodes() []string {
	return []string{
		TextInternalFault, TextMethodNotAllowed, TextOriginRefused,
		TextCSRFUnavailable, TextCSRFMissing, TextCSRFExpired, TextCSRFInvalid,
		TextMoreFindings,
	}
}

// internalText names the internal fault that is logged under the request id.
func internalText(id string) *Text {
	return &Text{Code: TextInternalFault, Values: Values{"request": id}}
}

// middlewareText names a refusal of the shared request layer by its code, never by
// its message, which a caller words freely. A code of a product's own has no
// text here: the product words it.
func middlewareText(code, id string) *Text {
	switch code {
	case route.CodePanic:
		return internalText(id)
	case csrf.CodeUnavailable:
		return &Text{Code: TextCSRFUnavailable, Values: Values{"request": id}}
	case route.CodeMethodNotAllowed, route.CodeCORSRefused, csrf.CodeMissing, csrf.CodeExpired, csrf.CodeInvalid:
		return &Text{Code: code}
	}
	return nil
}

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

// MaxValues is how many values a [Text] may have. A sentence has room for no
// more, and an answer needs a limit.
const MaxValues = 8

// WithText returns a copy of e that also names its text by code.
func (e *Error) WithText(code string, values Values) *Error {
	c := *e
	c.Text = &Text{Code: code, Values: values}
	return &c
}

// Check says why t cannot be sent: it has no code, more than [MaxValues] values, or
// a value of another kind. That is a mistake in the program, never in what a user
// typed; pkg/apierr/apierrtest finds it in a product's tests.
func (t *Text) Check() error {
	if t.Code == "" {
		return errors.New("a text without a code")
	}
	if n := len(t.Values); n > MaxValues {
		return fmt.Errorf("text %s has %d values, at most %d are sent", t.Code, n, MaxValues)
	}
	for name, value := range t.Values {
		if _, ok := wireValue(value); !ok {
			return fmt.Errorf("text %s: value %s is a %T, not a string or a finite number", t.Code, name, value)
		}
	}
	return nil
}

// Wire is t as it is sent, its strings cut to a length, or nil when it fails
// [Text.Check]: a text with a gap would read worse than the message. An [Error]
// does this itself; anything else that sends or stores a Text calls it.
func (t *Text) Wire() *Text {
	if t == nil || t.Check() != nil {
		return nil
	}
	values := make(Values, len(t.Values))
	for name, value := range t.Values {
		values[name], _ = wireValue(value)
	}
	return &Text{Code: t.Code, Values: values}
}

func wireValue(value any) (any, bool) {
	v := reflect.ValueOf(value)
	switch {
	case v.Kind() == reflect.String:
		return truncate(v.String(), maxDetailReason), true
	case v.CanInt():
		return v.Int(), true
	case v.CanUint():
		return v.Uint(), true
	case v.CanFloat() && !math.IsNaN(v.Float()) && !math.IsInf(v.Float(), 0):
		return v.Float(), true
	}
	return nil, false
}
