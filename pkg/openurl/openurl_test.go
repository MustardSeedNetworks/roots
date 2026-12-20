// SPDX-License-Identifier: BUSL-1.1

package openurl_test

import (
	"errors"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/openurl"
)

func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		name, url string
		ok        bool
	}{
		{"setup link", "https://localhost:8445/setup#code=ABCDEFGHJK", true},
		{"ipv6", "https://[::1]:8443/setup#code=AB", true},
		{"http", "http://localhost:8445/setup", false},
		{"file", "file:///C:/Windows/System32/calc.exe", false},
		{"custom scheme", "ms-settings:privacy", false},
		{"relative", "/setup#code=AB", false},
		{"no host", "https:///setup", false},
		{"user info", "https://evil@localhost:8445/", false},
		{"space", "https://localhost:8445/setup x", false},
		{"quote", `https://localhost:8445/"x`, false},
		{"newline", "https://localhost:8445/\nx", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := openurl.Validate(tc.url)
			if tc.ok && err != nil {
				t.Fatalf("Validate(%q) = %v; want nil", tc.url, err)
			}
			if !tc.ok && !errors.Is(err, openurl.ErrURL) {
				t.Fatalf("Validate(%q) = %v; want ErrURL", tc.url, err)
			}
		})
	}
}

func TestOpenRefusesBeforeRunning(t *testing.T) {
	if err := openurl.Open(t.Context(), "file:///etc/passwd"); !errors.Is(err, openurl.ErrURL) {
		t.Fatalf("Open(file:) = %v; want ErrURL", err)
	}
}
