// SPDX-License-Identifier: BUSL-1.1

package apierr_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/csrf"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver/route"
)

func numbered(n int) apierr.Values {
	values := apierr.Values{}
	for i := range n {
		values[fmt.Sprintf("v%d", i)] = i
	}
	return values
}

func lossStep() *apierr.Error {
	return apierr.Invalid("size", "The step 0.05% is too small.", "Use at least 0.1%.")
}

// What the shared request layer refuses is named by its code, whatever the message
// says. A 500 has the request ID, which its hint asks the reader to report.
func TestErrorFuncText(t *testing.T) {
	tests := []struct {
		code   string
		status int
		want   string // "" when a product words the refusal itself
		fault  bool
	}{
		{route.CodeMethodNotAllowed, http.StatusMethodNotAllowed, "method_not_allowed", false},
		{route.CodeCORSRefused, http.StatusForbidden, "cors_origin_refused", false},
		{route.CodePanic, http.StatusInternalServerError, "internal_fault", true},
		{csrf.CodeUnavailable, http.StatusInternalServerError, "csrf_unavailable", true},
		{csrf.CodeMissing, http.StatusForbidden, "csrf_token_missing", false},
		{csrf.CodeExpired, http.StatusForbidden, "csrf_token_expired", false},
		{csrf.CodeInvalid, http.StatusForbidden, "csrf_token_invalid", false},
		{"insufficient_role", http.StatusForbidden, "", false},
		{"", http.StatusUnauthorized, "", false},
	}
	var sent []string
	for _, tc := range tests {
		t.Run(tc.code, func(t *testing.T) {
			var l logged
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			apierr.ErrorFunc(l.logger())(rec, req, tc.status, tc.code, "The request was refused.")
			b := decode(t, rec)
			if b.Message != "The request was refused." {
				t.Errorf("message = %q, want the caller's", b.Message)
			}
			if tc.want == "" {
				if b.Text != nil {
					t.Errorf("text = %+v, want none", b.Text)
				}
				return
			}
			want := &apierr.Text{Code: tc.want}
			if tc.fault {
				want.Values = apierr.Values{"request": b.RequestID}
			}
			if !reflect.DeepEqual(b.Text, want) {
				t.Errorf("text = %+v, want %+v", b.Text, want)
			}
			if line := l.line(t); line["text_code"] != tc.want || line["request_id"] != b.RequestID {
				t.Errorf("log line = %v, want the text code and request ID of the reply", line)
			}
			sent = append(sent, tc.want)
		})
	}
	sent = append(sent, apierr.TextMoreFindings) // from a list of findings, not from ErrorFunc
	slices.Sort(sent)
	listed := slices.Sorted(slices.Values(apierr.TextCodes()))
	if !slices.Equal(sent, listed) {
		t.Errorf("TextCodes() = %q, but these are sent: %q", listed, sent)
	}
}

func TestInternalFaultText(t *testing.T) {
	var l logged
	rec := httptest.NewRecorder()
	apierr.Write(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil), l.logger(), errors.New("raw"))
	b := decode(t, rec)
	want := &apierr.Text{Code: apierr.TextInternalFault, Values: apierr.Values{"request": b.RequestID}}
	if !reflect.DeepEqual(b.Text, want) {
		t.Errorf("text = %+v, want %+v", b.Text, want)
	}
}

func TestWithText(t *testing.T) {
	type limit string
	long := strings.Repeat("a", 600)
	tests := []struct {
		name   string
		code   string
		values apierr.Values
		want   string // the "text" member, "" when it is left out
	}{
		{"strings and numbers", "loss_step", apierr.Values{"size": 0.05, "max": 50, "count": uint8(3), "unit": limit("%")},
			`{"code":"loss_step","values":{"count":3,"max":50,"size":0.05,"unit":"%"}}`},
		{"no values", "loss_step", nil, `{"code":"loss_step"}`},
		{"a long string is cut", "loss_step", apierr.Values{"v": long},
			`{"code":"loss_step","values":{"v":"` + long[:500] + `…"}}`},
		{"no code", "", nil, ""},
		{"an error", "loss_step", apierr.Values{"size": 1, "v": errors.New("raw")}, ""},
		{"not a finite number", "loss_step", apierr.Values{"v": math.NaN()}, ""},
		{"nothing", "loss_step", apierr.Values{"v": nil}, ""},
		{"as many values as a text may have", "loss_step", numbered(apierr.MaxValues),
			`{"code":"loss_step","values":{"v0":0,"v1":1,"v2":2,"v3":3,"v4":4,"v5":5,"v6":6,"v7":7}}`},
		{"one value too many", "loss_step", numbered(apierr.MaxValues + 1), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plain := lossStep()
			e := plain.WithText(tc.code, tc.values)
			if plain.Text != nil {
				t.Error("WithText changed the original")
			}
			var logs bytes.Buffer
			rec := httptest.NewRecorder()
			apierr.Write(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil), slog.New(slog.NewJSONHandler(&logs, nil)), e)
			meta, err := url.PathUnescape(e.ConnectMeta("REQ"))
			if err != nil {
				t.Fatal(err)
			}
			for where, raw := range map[string][]byte{"body": rec.Body.Bytes(), "Connect metadata": []byte(meta)} {
				var got struct {
					Hint string          `json:"hint"`
					Text json.RawMessage `json:"text"`
				}
				if err := json.Unmarshal(raw, &got); err != nil {
					t.Fatal(err)
				}
				if string(got.Text) != tc.want || got.Hint != plain.Hint {
					t.Errorf("%s: text %s, hint %q; want text %s and the English hint", where, got.Text, got.Hint, tc.want)
				}
			}
			if !strings.Contains(rec.Body.String(), plain.Message) {
				t.Errorf("body %s lacks the English message", rec.Body)
			}
			var line map[string]any
			if err := json.Unmarshal(logs.Bytes(), &line); err != nil {
				t.Fatal(err)
			}
			if line["text_code"] != tc.code || line["text_sent"] != (tc.want != "") || strings.Contains(logs.String(), "aaa") {
				t.Errorf("log line %v, want the code, whether it was sent and no values", line)
			}
		})
	}
}
