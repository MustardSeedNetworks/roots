// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
)

func internalTestKey(t *testing.T, priv ed25519.PrivateKey, payload Payload) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return tokenScheme + "." + base64.RawURLEncoding.EncodeToString(raw) + "." +
		base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, raw))
}

func TestAWithdrawnKeyIsRefused(t *testing.T) {
	t.Parallel()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	policy := internalTestPolicy()
	payload := Payload{Version: payloadVersion, Product: policy.ProductName, Serial: "GONE123", Tier: policy.TrialTier}
	_, payload.Code, _ = policy.FeaturesForTier(payload.Tier)
	withdrawn := internalTestKey(t, priv, payload)
	payload.Serial = "GOOD123"
	good := internalTestKey(t, priv, payload)
	payload.Serial, payload.Tier = "GONE123", 99
	otherTier := internalTestKey(t, priv, payload)

	dir, trust := t.TempDir(), mustCurrentUserTrust(t)
	open := func(v *Verifier) *Manager {
		m, openErr := NewManagerWithDir(v, policy, dir, trust)
		if openErr != nil {
			t.Fatal(openErr)
		}
		return m
	}
	if res := open(NewVerifier(pub, policy)).Activate(withdrawn); !res.Success {
		t.Fatalf("activated before it was withdrawn: %+v", res)
	}

	v := NewVerifier(pub, policy)
	sum := sha256.Sum256([]byte("GONE123"))
	v.withdrawn = append(v.withdrawn, hex.EncodeToString(sum[:]))
	m := open(v)
	if m.IsActivated() || m.LoadStatus() != StatusUnverified || m.HasFeature("feat_a") || m.GetState().Features != nil {
		t.Errorf("still in force after it was withdrawn: %s, %+v", m.LoadStatus(), m.GetState())
	}
	var rejected *RejectError
	if !errors.As(m.LoadError(), &rejected) || rejected.Reason != ReasonWithdrawn {
		t.Errorf("LoadError = %v", m.LoadError())
	}
	if m.TrialAvailable() || m.StartTrial().Success {
		t.Error("a trial replaced it")
	}
	if res := m.Activate(withdrawn); res.Success || res.Reason != ReasonWithdrawn || res.Hint == "" {
		t.Errorf("Activate = %+v", res)
	}
	if info := v.Validate(otherTier); info.Reason != ReasonUnknownTier {
		t.Errorf("a tier nobody knows is reported as %q", info.Reason)
	}
	if res := m.Activate(good); !res.Success || !m.IsActivated() {
		t.Errorf("a normal key: %+v", res)
	}
}

func TestBothVerifiersKnowTheWithdrawnSerials(t *testing.T) {
	t.Parallel()
	for _, v := range []*Verifier{NewProductionVerifier(internalTestPolicy()), NewVerifier(nil, internalTestPolicy())} {
		if len(v.withdrawn) == 0 {
			t.Error("a verifier without them")
		}
		for _, sum := range v.withdrawn {
			if raw, err := hex.DecodeString(sum); err != nil || len(raw) != sha256.Size {
				t.Errorf("%q is no SHA-256", sum)
			}
		}
	}
}
