// SPDX-License-Identifier: BUSL-1.1

package redact_test

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

func forms(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	list := make([]int, len(raw))
	for i, b := range raw {
		list[i] = int(b)
	}
	numbers, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"bytes":              string(raw),
		"quoted":             fmt.Sprintf("%q", raw),
		"base64":             base64.StdEncoding.EncodeToString(raw),
		"base64, no padding": base64.RawStdEncoding.EncodeToString(raw),
		"base64url":          base64.RawURLEncoding.EncodeToString(raw),
		"base64url, padded":  base64.URLEncoding.EncodeToString(raw),
		"hex":                hex.EncodeToString(raw),
		"upper-case hex":     fmt.Sprintf("%X", raw),
		"spaced hex":         fmt.Sprintf("% x", raw),
		"colon hex":          strings.ReplaceAll(fmt.Sprintf("% X", raw), " ", ":"),
		"numbers":            fmt.Sprintf("%d", raw),
		"JSON numbers":       string(numbers),
		"Go syntax":          fmt.Sprintf("%#v", raw),
	}
}

// Whichever way the caller knows the secret, every way to write it goes.
func TestEncodingsHaveEveryFormOfBytes(t *testing.T) {
	t.Parallel()
	raw := []byte("\x00\xfb\xff\xfe~~~???>>>\x10 32 bytes long\x80\x81\x82")
	for _, known := range []string{string(raw), base64.StdEncoding.EncodeToString(raw),
		base64.RawURLEncoding.EncodeToString(raw), hex.EncodeToString(raw)} {
		for name, form := range forms(t, raw) {
			got := redact.Values("seen "+form+" here", redact.Encodings(known))
			if strings.Contains(got, strings.Trim(form, `"[]=`)) || !strings.HasPrefix(got, "seen ") || !strings.HasSuffix(got, " here") {
				t.Errorf("known as %q, %s: %q", known, name, got)
			}
		}
	}
	for name, form := range forms(t, []byte("public")) {
		if got := redact.Values(form, redact.Encodings("public")); strings.Contains(got, strings.Trim(form, `"[]=`)) {
			t.Errorf("a word, %s: %q", name, got)
		}
	}
}

func TestShapesRemoveWhatHasThem(t *testing.T) {
	t.Parallel()
	r := redact.New(redact.Options{Shapes: []*regexp.Regexp{regexp.MustCompile(`xy_pat_[0-9a-f]+`)}})
	token := "xy_pat_" + strings.Repeat("ab", 8)
	for _, text := range []string{"sent " + token + " twice", `"` + token + `"`, "/v1/" + token + "/x"} {
		if got := r.String(text); strings.Contains(got, "abab") || !strings.Contains(got, redact.Placeholder) {
			t.Errorf("String(%q) = %q", text, got)
		}
		if redact.String(text) != text {
			t.Errorf("the package-level String knows the product's shape: %q", redact.String(text))
		}
	}
}

func TestSetupCodesHaveAShape(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"use ABCDE-FGHJK-23456-MNPQR now", "open https://localhost:8443/setup#code=ABCDEFGHJK23456MNPQR"} {
		if got := redact.String(text); strings.Contains(got, "FGHJK") {
			t.Errorf("String(%q) = %q", text, got)
		}
	}
}

func TestStringKeepsJSONWhole(t *testing.T) {
	t.Parallel()
	const in = "{\n  \"auth\": {\n    \"password\": \"hunter2000\"\n  },\n  \"tokens\": [\n    1\n  ],\n" +
		"  \"secretSet\": true,\n  \"token\": null\n}"
	got := redact.String(in)
	if want := strings.Replace(in, "hunter2000", redact.Placeholder, 1); got != want {
		t.Errorf("String = %s", got)
	}
	if got = redact.String("password=true,rest token=falsey"); got != "password=[REDACTED] token=[REDACTED]" {
		t.Errorf("String = %q", got)
	}
}

// What a support bundle is read for.
func TestHarmlessValuesStay(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		`{"version":"0.31.0","commit":"1aceae4b0c5d6e7f8091a2b3c4d5e6f708192a3b","built":"2026-12-23T10:00:00Z"}`,
		`{"id":"8f6f8712-bdd4-4ad7-a5b7-91f4d543dcd1","bssid":"aa:bb:cc:dd:ee:ff","ready":true,"port":8443}`,
		"fingerprint SHA256:2jmj7l5rSw0yVb/vlWAYkK/YBwk+N1yGqj0d0y0gQ3s",
		"/setup is open", "192.0.2.10 fe80::1 10.0.0.0/24 [1 2 3]",
	} {
		if got := redact.Values(redact.String(text), []string{"a-secret-of-another-kind"}); got != text {
			t.Errorf("%q became %q", text, got)
		}
	}
}
