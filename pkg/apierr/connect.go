// SPDX-License-Identifier: BUSL-1.1

package apierr

import (
	"encoding/json"
	"net/url"
	"sort"
	"strings"
)

// ConnectMetaKey is the Connect error-metadata header carrying the fields a
// Connect error has no slot for (code, hint, field, request ID, retry advice,
// details, text).
const ConnectMetaKey = "Msn-Error"

// maxConnectMeta bounds the header's value in bytes. WebKit cuts one at 16 KB
// without a word, and JSON that was cut loses the hint and the request ID too.
const maxConnectMeta = 8 << 10

type connectMeta struct {
	Code       Code     `json:"code"`
	Hint       string   `json:"hint,omitempty"`
	Field      string   `json:"field,omitempty"`
	RequestID  string   `json:"requestId"`
	RetryAfter int      `json:"retryAfter,omitempty"`
	Details    []Detail `json:"details,omitempty"`
	Text       *Text    `json:"text,omitempty"`
}

func (m connectMeta) encode() string {
	raw, _ := json.Marshal(m)
	return url.PathEscape(string(raw))
}

func (m connectMeta) fits() bool { return len(m.encode()) <= maxConnectMeta }

// ConnectMeta returns the [ConnectMetaKey] value for e: the JSON [Body]
// without the message (the Connect error's own message carries it),
// percent-encoded so any text survives as a header value. A browser decodes
// it with JSON.parse(decodeURIComponent(value)).
//
// It is at most 8 KB. What does not fit is left out in this order: findings from
// the end of the list, each whole, with a last entry for how many
// ([TextMoreFindings]); then the text; then the end of the hint.
//
// Trellis wraps a resolved error as:
//
//	e, id := apierr.Resolve(ctx, logger, err)
//	ce := connect.NewError(connect.Code(e.Code.ConnectCode()), errors.New(e.Message))
//	ce.Meta().Set(apierr.ConnectMetaKey, e.ConnectMeta(id))
func (e *Error) ConnectMeta(requestID string) string {
	b := e.body(requestID)
	m := connectMeta{b.Code, b.Hint, truncate(b.Field, maxDetailReason), b.RequestID, b.RetryAfter, b.Details, b.Text}
	if m.fits() {
		return m.encode()
	}
	if len(e.Details) > 0 {
		kept := sort.Search(min(len(e.Details), MaxDetails), func(n int) bool {
			m.Details = firstDetails(e.Details, n+1)
			return !m.fits()
		})
		m.Details = firstDetails(e.Details, kept)
	}
	if !m.fits() {
		m.Text = nil
	}
	if !m.fits() {
		hint := m.Hint
		size := sort.Search(len(hint), func(n int) bool {
			m.Hint = shortHint(hint, n+1)
			return !m.fits()
		})
		m.Hint = shortHint(hint, size)
	}
	return m.encode()
}

// shortHint is hint cut to at most limit bytes, after a word and never inside a
// command in backticks, or "" when no whole sentence is left.
func shortHint(hint string, limit int) string {
	if len(hint) <= limit {
		return hint
	}
	cut := max(strings.LastIndexAny(hint[:limit+1], " \n"), 0)
	if strings.Count(hint[:cut], "`")%2 == 1 {
		cut = strings.LastIndexByte(hint[:cut], '`')
	}
	short := strings.TrimSpace(hint[:cut])
	if !strings.Contains(short+" ", ". ") {
		return ""
	}
	return short + " …"
}
