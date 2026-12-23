// SPDX-License-Identifier: BUSL-1.1

package redact_test

import (
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

func TestCredentialsInWebAddresses(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"GET https://s3cr3tvalue@10.0.0.5:8443/latest: 401", "GET https://[REDACTED]@10.0.0.5:8443/latest: 401"},
		{"GET https://x.example/a?sp=r&sig=s3cr3tvalue&v=2 end", "GET https://x.example/a?sp=r&sig=[REDACTED]&v=2 end"},
		{"https://x.example/a?key=s3cr3tvalue", "https://x.example/a?key=[REDACTED]"},
		{`{"u":"https://x.example/a?v=2\u0026sig=s3cr3tvalue"}`, `{"u":"https://x.example/a?v=2\u0026sig=[REDACTED]"}`},
		{`{"u":"https://x.example/a?v=2\u0026token=s3cr3tval"}`, `{"u":"https://x.example/a?v=2\u0026token=[REDACTED]"}`},
		{"ssh://t0ken@host/repo", "ssh://[REDACTED]@host/repo"},
		{"https://t0ken@mirror:8443/x", "https://[REDACTED]@mirror:8443/x"},
		{"https://t0ken@[2001:db8::1]:8443/x", "https://[REDACTED]@[2001:db8::1]:8443/x"},
		{"https://t%40k:e%2Fn@192.0.2.1", "https://[REDACTED]@192.0.2.1"},
		{"https://x.example/r?to=https%3A%2F%2Ft0k%3Aen%40192.0.2.1%2Fa", "https://x.example/r?to=https%3A%2F%2F[REDACTED]%40192.0.2.1%2Fa"},
		{"https://x.example/r?to=https%3A%2F%2Fh%2Fa%40b", "https://x.example/r?to=https%3A%2F%2Fh%2Fa%40b"},
		{`{"a":"https://x.example","b":"x@y"}`, `{"a":"https://x.example","b":"x@y"}`},
		{"https://x.example/a?v=2&amp;signature=s3cr3t end", "https://x.example/a?v=2&amp;signature=[REDACTED] end"},
		{"https://x.example/a?code=s3cr3t code=7", "https://x.example/a?code=[REDACTED] code=7"},
		{"https://u:p/w@mirror/x and https://u:1p#w?@mirror", "https://[REDACTED]@mirror/x and https://[REDACTED]@mirror"},
		{"http://h:80/a@b http://[::1]:80/a@b http://h/a:b/c@d", "http://h:80/a@b http://[::1]:80/a@b http://h/a:b/c@d"},
		{"https://mirror.example/niac/v1?v=2", "https://mirror.example/niac/v1?v=2"},
	}
	for _, tt := range tests {
		if got := redact.String(tt.in); got != tt.want {
			t.Errorf("String(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestAddress(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"https://t0ken@192.0.2.1:8443/a":     "https://192.0.2.1:8443/a",
		"https://u:p@[2001:db8::1]/a":        "https://[2001:db8::1]/a",
		"https://m/a%20b?sv=2&sig=t0ken&t0k": "https://m/a%20b?sv=[REDACTED]&sig=[REDACTED]&[REDACTED]",
		"https://m/a#t0ken":                  "https://m/a",
		"https://u:t0/ken@m/a":               redact.NotAnAddress,
		"https://t0/ken@m/a":                 redact.NotAnAddress,
		"https://u:1?ken@m/a":                redact.NotAnAddress,
		"https://t0%zz@m/a":                  redact.NotAnAddress,
		"github":                             "github", "/srv/releases": "/srv/releases", "": "",
	} {
		if got := redact.Address(address); got != want {
			t.Errorf("Address(%q) = %q, want %q", address, got, want)
		}
	}
}
