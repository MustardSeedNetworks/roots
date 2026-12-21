// SPDX-License-Identifier: BUSL-1.1

package redact_test

import (
	"net/url"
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
	want := []string{"123456", "hunter22", "privcomm", "tok-abcdef"}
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
