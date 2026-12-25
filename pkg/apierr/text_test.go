// SPDX-License-Identifier: BUSL-1.1

package apierr_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

func lossStep() *apierr.Error {
	return apierr.Invalid("size", "The step 0.05% is too small.", "Use at least 0.1%.")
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
