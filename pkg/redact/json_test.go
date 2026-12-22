// SPDX-License-Identifier: BUSL-1.1

package redact_test

import (
	"encoding/json"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

func TestJSONRemovesByKeyAndReportsWhatItRemoved(t *testing.T) {
	t.Parallel()
	in := `{
	  "name": "lab",
	  "admin_password": "hunter22",
	  "smtp": {"host": "mail.example", "auth_token": "tok-abcdef", "port": 587},
	  "snmp": [{"community": "privcomm"}, {"community": "privcomm"}],
	  "pin": 123456,
	  "api_key": "",
	  "session": null,
	  "proxy": "PROXY",
	  "ratio": 0.30000000000000004,
	  "short_secret": "ab"
	}`
	proxy := url.URL{Scheme: "https", User: url.UserPassword("bob", "s3cretpw"), Host: "proxy.example:3128", Path: "/"}
	in = strings.Replace(in, "PROXY", proxy.String(), 1)
	out, removed, err := redact.New(redact.Options{}).JSON([]byte(in), nil)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	doc := string(out)
	for _, leaked := range []string{"hunter22", "tok-abcdef", "privcomm", "123456", "s3cretpw", `"ab"`} {
		if strings.Contains(doc, leaked) {
			t.Errorf("output still holds %q:\n%s", leaked, doc)
		}
	}
	for _, kept := range []string{`"lab"`, `"mail.example"`, "587", `"api_key": ""`, `"session": null`, "0.30000000000000004"} {
		if !strings.Contains(doc, kept) {
			t.Errorf("output lost %s:\n%s", kept, doc)
		}
	}
	want := []string{"123456", "hunter22", "privcomm", "s3cretpw", "tok-abcdef"}
	if !slices.Equal(removed, want) {
		t.Errorf("removed = %q, want %q", removed, want)
	}
}

func TestJSONTakesTheProductKeyPolicy(t *testing.T) {
	t.Parallel()
	in := `{"token_file": "/etc/seed/token", "user": {"name": "admin", "salt": "pepper-salt"}}`

	notPaths := func(key string) bool {
		return redact.Key(key) && !strings.HasSuffix(key, "_file")
	}
	out, _, err := redact.New(redact.Options{}).JSON([]byte(in), notPaths)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "/etc/seed/token") {
		t.Errorf("the policy's path exemption was not applied:\n%s", out)
	}

	every := func(string) bool { return true }
	out, removed, err := redact.New(redact.Options{}).JSON([]byte(in), every)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "admin") || strings.Contains(string(out), "pepper-salt") {
		t.Errorf("an every-key policy left a string:\n%s", out)
	}
	if !slices.Equal(removed, []string{"/etc/seed/token", "admin", "pepper-salt"}) {
		t.Errorf("removed = %q", removed)
	}
}

func TestJSONRefusesInvalidInput(t *testing.T) {
	t.Parallel()
	for _, in := range []string{`{"a":`, `{"a":1} {"b":2}`, `{"a":1} x`} {
		if _, _, err := redact.New(redact.Options{}).JSON([]byte(in), nil); err == nil {
			t.Errorf("JSON accepted %q", in)
		}
	}
}

// TestJSONTakesURLsApart uses a policy that calls nothing secret, so only the
// URL rules can remove anything.
func TestJSONTakesURLsApart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		in      string
		want    string
		removed []string
	}{
		{
			name:    "webhook URL is the credential",
			in:      `{"webhook_url":"https://hooks.example.com/services/T000/XXXXSECRETXXXX"}`,
			want:    `{"webhook_url":"[REDACTED]"}`,
			removed: []string{"XXXXSECRETXXXX", "https://hooks.example.com/services/T000/XXXXSECRETXXXX"},
		},
		{
			name:    "URL below a webhook object, and only the URL",
			in:      `{"webhook":{"url":"https://hooks.example.com/T000/XXXXSECRETXXXX","format":"json","retries":3}}`,
			want:    `{"webhook":{"url":"[REDACTED]","format":"json","retries":3}}`,
			removed: []string{"XXXXSECRETXXXX", "https://hooks.example.com/T000/XXXXSECRETXXXX"},
		},
		{
			name: "receivers in a list, notifications, query and userinfo tokens",
			in:   `{"alertReceivers":["https://r.example/in/tok-aaaa1111"],"notification_endpoint":"https://bob:pw-cccc3333@n.example/x?y=tok-bbbb2222"}`,
			want: `{"alertReceivers":["[REDACTED]"],"notification_endpoint":"[REDACTED]"}`,
			removed: []string{
				"https://bob:pw-cccc3333@n.example/x?y=tok-bbbb2222", "https://r.example/in/tok-aaaa1111",
				"pw-cccc3333", "tok-aaaa1111", "tok-bbbb2222",
			},
		},
		{
			name:    "userinfo token with no password",
			in:      `{"feed":"https://tok-cccc3333@feed.example.com/x"}`,
			want:    `{"feed":"https://[REDACTED]@feed.example.com/x"}`,
			removed: []string{"tok-cccc3333"},
		},
		{
			name:    "credential query parameters",
			in:      `{"feed":"https://feed.example.com/x?format=json&api_key=key-dddd4444&sig=sig-eeee5555&code="}`,
			want:    `{"feed":"https://feed.example.com/x?api_key=[REDACTED]&code=&format=json&sig=[REDACTED]"}`,
			removed: []string{"key-dddd4444", "sig-eeee5555"},
		},
		{
			name: "other URLs and strings are kept as written",
			in:   `{"a":"https://example.com/docs?page=2&b=1","b":"not://","c":"host:8443","webhook_format":"json"}`,
			want: `{"a":"https://example.com/docs?page=2&b=1","b":"not://","c":"host:8443","webhook_format":"json"}`,
		},
	}
	none := func(string) bool { return false }
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, removed, err := redact.New(redact.Options{}).JSON([]byte(tt.in), none)
			if err != nil {
				t.Fatal(err)
			}
			var got, want any
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tt.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %s\nwant %s", out, tt.want)
			}
			if !slices.Equal(removed, tt.removed) {
				t.Errorf("removed = %q, want %q", removed, tt.removed)
			}
		})
	}
}

// TestJSONReportsTheTokenOfASecretURL: a log line can quote a webhook's token
// without its URL, whoever called the key secret.
func TestJSONReportsTheTokenOfASecretURL(t *testing.T) {
	t.Parallel()
	in := `{"callback_secret":"https://hooks.example.com/T000/XXXXSECRETXXXX"}`
	_, removed, err := redact.New(redact.Options{}).JSON([]byte(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(removed, "XXXXSECRETXXXX") {
		t.Errorf("removed = %q", removed)
	}
}
