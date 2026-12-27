// SPDX-License-Identifier: BUSL-1.1

package apierr_test

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

var update = flag.Bool("update", false, "rewrite testdata/findings.json")

const (
	answers = "testdata/findings.json"
	metaMax = 8 << 10
)

func metaOf(t *testing.T, e *apierr.Error) (apierr.Body, int) {
	t.Helper()
	raw := e.ConnectMeta("REQ")
	plain, err := url.PathUnescape(raw)
	if err != nil {
		t.Fatal(err)
	}
	var b apierr.Body
	if err = json.Unmarshal([]byte(plain), &b); err != nil {
		t.Fatalf("Connect metadata is not JSON: %q", plain)
	}
	return b, len(raw)
}

// Both ways of sending a finding carry its code and values beside the English
// reason, and one without a usable text is sent as before. auth-ui's tests read the
// same file, so what they expect is what this package writes.
func TestFindingText(t *testing.T) {
	e := apierr.New(apierr.ConfigInvalid, "The configuration is invalid.", "Fix the problems listed.").WithDetails(
		apierr.Detail{Field: "vlan", Reason: "must be 1 to 4094, not 5000",
			Text: &apierr.Text{Code: "out_of_range", Values: apierr.Values{"min": 1, "max": 4094, "value": 5000}}},
		apierr.Detail{Field: "hostname", Reason: "is required", Text: &apierr.Text{Code: "required"}},
		apierr.Detail{Reason: "two devices share 10.0.0.1"},
		apierr.Detail{Field: "mtu", Reason: "cannot be read",
			Text: &apierr.Text{Code: "unreadable", Values: apierr.Values{"cause": errors.New("raw")}}},
	)
	var l logged
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	rec := httptest.NewRecorder()
	apierr.Write(rec, req, l.logger(), e)
	body := decode(t, rec)
	body.RequestID = "REQ"

	got, err := json.MarshalIndent(map[string]any{"body": body, "connect": e.ConnectMeta("REQ")}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *update {
		if err = os.WriteFile(answers, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(answers)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(want), "\r\n", "\n") != string(got) {
		t.Errorf("sent:\n%s\nwant, from %s:\n%s", got, answers, want)
	}
	if meta, _ := metaOf(t, e); !reflect.DeepEqual(meta.Details, body.Details) {
		t.Errorf("Connect metadata has %+v, the body %+v", meta.Details, body.Details)
	}

	line := l.line(t)
	if line["details"] != float64(4) || line["detail_texts_unsent"] != float64(1) ||
		!reflect.DeepEqual(line["detail_codes"], []any{"out_of_range", "required"}) {
		t.Errorf("log line = %v, want the number, the codes and the one text not sent", line)
	}
	for _, private := range []string{"5000", "vlan", "10.0.0.1", "raw"} {
		if strings.Contains(l.buf.String(), private) {
			t.Errorf("log line %s has %q from a finding", l.buf.String(), private)
		}
	}
}

func findings(n int) []apierr.Detail {
	out := make([]apierr.Detail, n)
	for i := range out {
		out[i] = apierr.Detail{Field: fmt.Sprintf("dispositivos[%d].vlan", i), Reason: "la VLAN está fuera de rango",
			Text: &apierr.Text{Code: "out_of_range", Values: apierr.Values{"name": "señal", "max": 4094}}}
	}
	return out
}

// The header holds as many whole findings as fit, from the front, and says how many
// are missing of all there were.
func TestConnectMetaKeepsWholeFindings(t *testing.T) {
	plain := apierr.New(apierr.ConfigInvalid, "Invalid.", "Fix the problems listed.").WithText("config_invalid", nil)
	cut := false
	for total := 1; total <= apierr.MaxDetails+20; total++ {
		all := findings(total)
		meta, size := metaOf(t, plain.WithDetails(all...))
		if size > metaMax {
			t.Fatalf("%d findings: %d bytes, more than %d", total, size, metaMax)
		}
		if meta.Hint != plain.Hint || meta.Text == nil {
			t.Fatalf("%d findings: hint %q, text %v; the findings go first", total, meta.Hint, meta.Text)
		}
		kept := meta.Details
		if len(kept) == total && kept[total-1].Text.Code != apierr.TextMoreFindings {
			if cut {
				t.Fatalf("%d findings fit, fewer did not", total)
			}
			continue
		}
		cut = true
		last := kept[len(kept)-1]
		kept = kept[:len(kept)-1]
		if last.Text == nil || last.Text.Code != apierr.TextMoreFindings || last.Text.Values["count"] != float64(total-len(kept)) {
			t.Fatalf("%d findings, %d kept, last entry %+v with %+v", total, len(kept), last, last.Text)
		}
		for i, d := range kept {
			if d.Field != all[i].Field || d.Text == nil || d.Text.Code != "out_of_range" {
				t.Fatalf("finding %d is %+v, want it whole and in its place", i, d)
			}
		}
		if size < metaMax-600 {
			t.Fatalf("%d findings: %d bytes, there was room for another", total, size)
		}
	}
	if !cut {
		t.Fatal("no list was cut")
	}
}

// What is long without its findings loses the text, then the end of the hint. The
// code and the request ID always arrive.
func TestConnectMetaOfLongParts(t *testing.T) {
	const first = "Lösche die Datei."
	long := strings.Repeat("é", 250)
	values := apierr.Values{}
	for i := range apierr.MaxValues {
		values[fmt.Sprintf("v%d", i)] = long
	}
	tests := []struct {
		name     string
		hint     string
		field    string
		details  []apierr.Detail
		wantText bool
		wantHint func(string) bool
	}{
		{"one finding too long", first, "", []apierr.Detail{{Reason: long, Text: &apierr.Text{Code: "c", Values: values}}}, true,
			func(h string) bool { return h == first }},
		{"a long hint", first + strings.Repeat(" straße", 2000), "", findings(3), false,
			func(h string) bool { return strings.HasSuffix(h, " straße …") }},
		{"a command across the limit", first + " Run `rm" + strings.Repeat(" straße", 2000) + "`.", "", nil, false,
			func(h string) bool { return h == first+" Run …" }},
		{"no whole sentence left", strings.Repeat("straße ", 2000) + ".", "", nil, false,
			func(h string) bool { return h == "" }},
		{"one endless word", first + strings.Repeat("é", 9000), "", nil, false,
			func(h string) bool { return h == "" }},
		{"a long field", first, strings.Repeat("é", 9000), nil, true,
			func(h string) bool { return h == first }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := apierr.New(apierr.ConfigInvalid, "Invalid.", tc.hint).WithField(tc.field).
				WithText("config_invalid", nil).WithDetails(tc.details...)
			meta, size := metaOf(t, e)
			if size > metaMax || meta.Code != apierr.ConfigInvalid || meta.RequestID != "REQ" {
				t.Errorf("%d bytes, code %q, request %q", size, meta.Code, meta.RequestID)
			}
			if (meta.Text != nil) != tc.wantText || !tc.wantHint(meta.Hint) {
				t.Errorf("text %v, hint of %d bytes ending %q", meta.Text, len(meta.Hint), meta.Hint[max(0, len(meta.Hint)-40):])
			}
			if len(tc.details) > 0 {
				if len(meta.Details) != 1 || meta.Details[0].Text.Values["count"] != float64(len(tc.details)) {
					t.Errorf("findings %+v, want only the number of them", meta.Details)
				}
			}
		})
	}
}
