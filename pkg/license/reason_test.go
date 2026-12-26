// SPDX-License-Identifier: BUSL-1.1

package license_test

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/license"
)

// Every rejection says which reason, why, and what to do next, instead of the
// one generic "not valid" it used to collapse into.
func TestValidateReportsTheReason(t *testing.T) {
	t.Parallel()
	pub, priv := testKeyPair(t)
	_, otherPriv := testKeyPair(t)
	v := license.NewVerifier(pub, testPolicy())
	good := signToken(t, priv, "testprod", "9001", "SER1", 2, 0)
	parts := strings.Split(good, ".")
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"product":"testprod","code":"9001","serial":"X","tier":2}`)) + "." + parts[2]

	tests := []struct {
		name    string
		key     string
		reason  license.Reason
		message string
	}{
		{"empty", "", license.ReasonMalformed, "not a complete license key"},
		{"half a paste", parts[0] + "." + parts[1], license.ReasonMalformed, "not a complete license key"},
		{"wrong scheme", "MSN9." + parts[1] + "." + parts[2], license.ReasonMalformed, "not a complete license key"},
		{"tampered payload", tampered, license.ReasonBadSignature, "a new key has replaced it"},
		{"signed by another key", signToken(t, otherPriv, "testprod", "9001", "SER1", 2, 0), license.ReasonBadSignature, "a new key has replaced it"},
		{"another product", signToken(t, priv, "seed", "9001", "SER1", 2, 0), license.ReasonWrongProduct, "for seed, not testprod"},
		{"unknown tier", signToken(t, priv, "testprod", "9001", "SER1", 99, 0), license.ReasonUnknownTier, "tier (99)"},
		{"code mismatch", signToken(t, priv, "testprod", "1234", "SER1", 2, 0), license.ReasonCodeMismatch, "product code does not match"},
		{"expired", signToken(t, priv, "testprod", "9001", "SER1", 2, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).Unix()), license.ReasonExpired, "expired on 2026-01-02 (UTC)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			info := v.Validate(tc.key)
			if info.Valid {
				t.Fatal("validated")
			}
			if info.Reason != tc.reason {
				t.Errorf("Reason = %q, want %q", info.Reason, tc.reason)
			}
			if !strings.Contains(info.ErrorMsg, tc.message) {
				t.Errorf("ErrorMsg = %q, want it to contain %q", info.ErrorMsg, tc.message)
			}
			if info.Hint == "" || info.Hint != tc.reason.Hint() {
				t.Errorf("Hint = %q", info.Hint)
			}
		})
	}
	if info := v.Validate(good); !info.Valid || info.Reason != "" || info.Hint != "" || info.ErrorMsg != "" {
		t.Errorf("a valid key carries a rejection: %+v", info)
	}
}

func TestActivateCarriesTheReason(t *testing.T) {
	t.Parallel()
	pub, priv := testKeyPair(t)
	m, err := license.NewManagerWithDir(license.NewVerifier(pub, testPolicy()), testPolicy(), t.TempDir(), testTrust(t))
	if err != nil {
		t.Fatal(err)
	}
	res := m.Activate(signToken(t, priv, "seed", "9001", "SER1", 2, 0))
	if res.Success || res.Reason != license.ReasonWrongProduct || res.Hint == "" {
		t.Errorf("Activate = %+v", res)
	}
	ended := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	res = m.Activate(signToken(t, priv, "testprod", "9001", "SER1", 2, ended.Unix()))
	if res.Reason != license.ReasonExpired || !res.ExpiresAt.Equal(ended) {
		t.Errorf("a key that ended: %+v", res)
	}
}

func TestEveryReasonHasAHint(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("reason.go")
	if err != nil {
		t.Fatal(err)
	}
	if declared := strings.Count(string(source), ` Reason = "`); len(license.Reasons()) != declared {
		t.Errorf("Reasons has %d of %d", len(license.Reasons()), declared)
	}
	for _, r := range license.Reasons() {
		if r.Hint() == "" {
			t.Errorf("%s has no hint", r)
		}
	}
	if license.Reason("nope").Hint() != "" {
		t.Error("unknown reason invented a hint")
	}
}
