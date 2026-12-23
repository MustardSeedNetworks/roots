// SPDX-License-Identifier: BUSL-1.1

package redact_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

func TestDocumentKeepsJSONWhole(t *testing.T) {
	t.Parallel()
	r := redact.New(redact.Options{})
	secrets := []string{"known-value", "845121"}
	tests := []struct{ in, want string }{
		{`{"tokenTTL": 3600, "passwordMinLength": 12, "tokens": [], "secret": {}}`, ""},
		{"{\n  \"auth\": {\n    \"mode\": \"local\",\n    \"maxAttempts\": 5\n  }\n}\n", ""},
		{`{"token":null,"secretSet":true,"password":"","n":-1.50e3,"u":"\u00e9<&>"}`, ""},
		{`[1,[2,{"a":[{}]}],"x"]`, ""},
		{`{"pin":4711,"next":1}`, `{"pin":"[REDACTED]","next":1}`},
		{`{"tokens":["a","b",7],"after":"a"}`, `{"tokens":["[REDACTED]","[REDACTED]","[REDACTED]"],"after":"a"}`},
		{`{"snmp.community" : "public" , "port":161}`, `{"snmp.community" : "[REDACTED]" , "port":161}`},
		{`{"tokens":[{"name":"ci","password":"x"}]}`, `{"tokens":[{"name":"ci","password":"[REDACTED]"}]}`},
		{`{"note":"known-value","id":845121}`, `{"note":"[REDACTED]","id":"[REDACTED]"}`},
		{`{"known-value":"k\u006eown-value"}`, `{"[REDACTED]":"[REDACTED]"}`},
		{`{"e":"password=hunter2 \"now\" <b>"}`, `{"e":"password=[REDACTED] \"now\" <b>"}`},
		{`{"u":"https://u:p@h/a","card":4111111111111111}`, `{"u":"https://[REDACTED]@h/a","card":"[REDACTED]"}`},
	}
	for _, tt := range tests {
		in, want := tt.in, tt.want
		if want == "" {
			want = in
		}
		got := r.Document(in, secrets)
		if got != want {
			t.Errorf("Document(%s)\n got %s\nwant %s", in, got, want)
		}
		if !json.Valid([]byte(got)) {
			t.Errorf("Document(%s) is not JSON: %s", in, got)
		}
		if again := r.Document(got, secrets); again != got {
			t.Errorf("Document again: %s", again)
		}
	}
}

func TestDocumentRedactsWhatIsNoDocumentAsText(t *testing.T) {
	t.Parallel()
	r := redact.New(redact.Options{})
	for _, in := range []string{
		"token=known-value", `{"token":"known-value"`, `{"a":1} {"token":"known-value"}`, `"known-value"`,
		`{"a":1}` + "\nknown-value", "[1] known-value",
	} {
		if got := r.Document(in, []string{"known-value"}); strings.Contains(got, "known") {
			t.Errorf("Document(%s) = %s", in, got)
		}
	}
	list := "[107,101,121,45,118,97,108]"
	if got := r.Document(`{"raw":`+list+`}`, redact.Encodings("key-val")); strings.Contains(got, "107,101") {
		t.Errorf("a secret as numbers stays: %s", got)
	}
}
