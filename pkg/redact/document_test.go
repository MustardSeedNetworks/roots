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
}

func TestDocumentRedactsASecretWrittenAsNumbers(t *testing.T) {
	t.Parallel()
	r := redact.New(redact.Options{})
	secrets := append(redact.Encodings("key-val"), "845121")
	for in, want := range map[string]string{
		`{"raw":[107,101,121,45,118,97,108],"n":1}`:                                                               `{"raw":"[REDACTED]","n":1}`,
		"{\n  \"raw\": [\n    107,\n    101,\n    121,\n    45,\n    118,\n    97,\n    108\n  ],\n  \"n\": 1\n}": "{\n  \"raw\": \"[REDACTED]\",\n  \"n\": 1\n}",
		`[[107,101,121,45,118,97,108],[1,2]]`:                                                                     `["[REDACTED]",[1,2]]`,
		`[107,101,121,45,118,97,108]`:                                                                             `"[REDACTED]"`,
		`[107,101,121,45,118,97,109]`:                                                                             `[107,101,121,45,118,97,109]`,
		`{"ids":[1,845121,3]}`:                                                                                    `{"ids":[1,"[REDACTED]",3]}`,
		`[]`:                                                                                                      `[]`,
	} {
		if got := r.Document(in, secrets); got != want {
			t.Errorf("Document(%s)\n got %s\nwant %s", in, got, want)
		}
	}
	// Not JSON: it must return.
	r.Document(`[1 07,101,121,45,118,97,108]`, secrets)
	r.Document(`[`, secrets)
}
