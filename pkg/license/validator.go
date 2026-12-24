// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// tierInvalid is the sentinel Info.Tier value before/on validation failure.
// Not exported: each product names its own tiers.
const tierInvalid = -1

// Info contains parsed license information.
type Info struct {
	Key         string    `json:"key"`
	Valid       bool      `json:"valid"`
	Tier        int       `json:"tier"`
	ProductCode string    `json:"productCode"`
	Serial      string    `json:"serial"`
	Activated   bool      `json:"activated"`
	ActivatedAt time.Time `json:"activatedAt,omitzero"`
	ExpiresAt   time.Time `json:"expiresAt,omitzero"`
	DeviceHash  string    `json:"deviceHash,omitempty"`
	MaxDevices  int       `json:"maxDevices"`
	Features    []string  `json:"features"`
	// ErrorMsg says why the key was not accepted, Reason is the machine form
	// and Hint the operator's next step; all three are empty when Valid.
	ErrorMsg string `json:"error,omitempty"`
	Reason   Reason `json:"reason,omitempty"`
	Hint     string `json:"hint,omitempty"`
}

// Validate verifies a signed token and maps it to product feature data via
// the Verifier's ProductPolicy. The signature is checked first (in
// parseAndVerify); only a genuinely signed, current-version payload reaches
// the product-specific interpretation below. A token whose term has run out
// is not valid.
func (v *Verifier) Validate(key string) *Info {
	info, err := v.verify(key)
	if err != nil {
		return info
	}
	if !info.ExpiresAt.IsZero() && time.Now().After(info.ExpiresAt) {
		info, _ = info.rejected(rejectExpired(info.ExpiresAt))
		return info
	}
	info.Valid = true
	return info
}

// verify authenticates a token and interprets its payload under the policy,
// stopping short of judging whether the term has run out. Expiry is a runtime
// condition rather than a property of the token, and re-reading persisted
// activation state needs the two apart: an authentic licence that has simply
// run out is a known file with a known meaning, while one that was never
// signed is a forgery. Only the second must fail closed.
//
// A non-nil error is a *RejectError: the token is not authentic for this
// product, and info carries the same reason, message and hint.
func (v *Verifier) verify(key string) (*Info, error) {
	info := &Info{
		Key:        strings.TrimSpace(key),
		Valid:      false,
		Tier:       tierInvalid,
		MaxDevices: v.policy.DefaultMaxDevices,
	}

	payload, err := v.parseAndVerify(key)
	if err != nil {
		var rej *RejectError
		if !errors.As(err, &rej) {
			rej = rejectMalformed(err)
		}
		return info.rejected(rej)
	}

	// A correctly signed token for a different product must not validate here.
	if payload.Product != v.policy.ProductName {
		return info.rejected(reject(ReasonWrongProduct,
			fmt.Sprintf("This license key is for %s, not %s.", payload.Product, v.policy.ProductName),
			errWrongProduct))
	}

	info.ProductCode = payload.Code
	info.Serial = payload.Serial

	// Tier and feature set are authoritative in-policy: the payload's tier is
	// mapped to the feature list the policy defines, so a signed token can
	// only grant what this build knows about. Features are never read from
	// the token.
	features, expectedCode, ok := v.policy.FeaturesForTier(payload.Tier)
	if !ok {
		return info.rejected(reject(ReasonUnknownTier,
			fmt.Sprintf("This version of %s does not recognize the license key's tier (%d).", v.policy.ProductName, payload.Tier),
			errUnknownTier))
	}
	info.Tier = payload.Tier
	info.Features = features

	if payload.Code != expectedCode {
		return info.rejected(reject(ReasonCodeMismatch,
			"The license key's product code does not match its tier.", errCodeMismatch))
	}

	serial := sha256.Sum256([]byte(payload.Serial))
	if slices.Contains(v.withdrawn, hex.EncodeToString(serial[:])) {
		return info.rejected(reject(ReasonWithdrawn, "This license key is no longer valid.", errWithdrawn))
	}

	if payload.MaxDevices > 0 {
		info.MaxDevices = payload.MaxDevices
	}
	if payload.ExpiresAt > 0 {
		info.ExpiresAt = time.Unix(payload.ExpiresAt, 0).UTC()
	}
	return info, nil
}

// Internal causes kept on a RejectError for logs and tests.
var (
	errWrongProduct = errors.New("license token names another product")
	errUnknownTier  = errors.New("license tier is not recognized by this product")
	errCodeMismatch = errors.New("product code does not match the token's tier")
	errWithdrawn    = errors.New("license serial is withdrawn")
)

// rejected records r on info and returns both, so a rejection is one line.
func (li *Info) rejected(r *RejectError) (*Info, error) {
	li.ErrorMsg = r.Message
	li.Reason = r.Reason
	li.Hint = r.Hint()
	return li, r
}

// FormatKey returns a signed token for display. Tokens are already
// display-ready (single line, copy/paste); only surrounding whitespace is
// trimmed. Unlike the old 16-char format, tokens must NOT have characters
// stripped — base64url uses '-' and '_'.
func FormatKey(key string) string {
	return strings.TrimSpace(key)
}

// HasFeature checks if the license includes a specific feature.
func (li *Info) HasFeature(feature string) bool {
	return slices.Contains(li.Features, feature)
}
