// SPDX-License-Identifier: BUSL-1.1

package passkeytest_test

import (
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/MustardSeedNetworks/roots/pkg/passkey"
	"github.com/MustardSeedNetworks/roots/pkg/passkey/passkeytest"
)

type account struct {
	handle      []byte
	credentials []webauthn.Credential
}

func (a *account) WebAuthnID() []byte                         { return a.handle }
func (a *account) WebAuthnName() string                       { return "operator" }
func (a *account) WebAuthnDisplayName() string                { return "Operator" }
func (a *account) WebAuthnCredentials() []webauthn.Credential { return a.credentials }

// TestRegisterThenSignIn drives both ceremonies through the fleet's real
// verification policy, so a product test built on the authenticator proves
// its routes, not a looser stand-in.
func TestRegisterThenSignIn(t *testing.T) {
	t.Parallel()
	cfg := passkey.ConfigFor("", 8445, "NIAC")
	service, err := passkey.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	authenticator := passkeytest.New(t, cfg.RPID, cfg.Origin)
	user := &account{handle: []byte("opaque-account-handle")}

	creation, session, err := service.BeginRegistration(user)
	if err != nil {
		t.Fatal(err)
	}
	body := authenticator.Register(t, creation.Response.Challenge.String(), user.handle)
	request := httptest.NewRequestWithContext(t.Context(), "POST", "/register/finish", bytes.NewReader(body))
	credential, err := service.FinishRegistration(user, *session, request)
	if err != nil {
		t.Fatalf("registration refused: %v", err)
	}
	if !bytes.Equal(authenticator.Handle, user.handle) {
		t.Fatalf("Handle = %q, want %q", authenticator.Handle, user.handle)
	}
	user.credentials = []webauthn.Credential{*credential}

	for want := uint32(1); want <= 2; want++ {
		assertion, session, err := service.BeginLogin()
		if err != nil {
			t.Fatal(err)
		}
		body := authenticator.Assert(t, assertion.Response.Challenge.String(), user.handle)
		request := httptest.NewRequestWithContext(t.Context(), "POST", "/login/finish", bytes.NewReader(body))
		resolve := func(rawID, handle []byte) (webauthn.User, error) {
			if !bytes.Equal(rawID, credential.ID) || !bytes.Equal(handle, user.handle) {
				t.Fatalf("resolve(%x, %q): not the registered credential", rawID, handle)
			}
			return user, nil
		}
		signedIn, updated, err := service.FinishLogin(resolve, *session, request)
		if err != nil {
			t.Fatalf("sign-in %d refused: %v", want, err)
		}
		if signedIn != user || updated.Authenticator.SignCount != want {
			t.Fatalf("sign-in %d: user %v, sign count %d", want, signedIn, updated.Authenticator.SignCount)
		}
		user.credentials = []webauthn.Credential{*updated}
	}
}

// TestAssertionForAnotherOriginIsRefused shows the authenticator signs what a
// browser on its own origin would, so the relying party's origin check bites.
func TestAssertionForAnotherOriginIsRefused(t *testing.T) {
	t.Parallel()
	cfg := passkey.ConfigFor("", 8445, "NIAC")
	service, err := passkey.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	user := &account{handle: []byte("opaque-account-handle")}
	creation, session, err := service.BeginRegistration(user)
	if err != nil {
		t.Fatal(err)
	}
	body := passkeytest.New(t, cfg.RPID, "https://evil.example").Register(t, creation.Response.Challenge.String(), user.handle)
	request := httptest.NewRequestWithContext(t.Context(), "POST", "/register/finish", bytes.NewReader(body))
	if _, err := service.FinishRegistration(user, *session, request); err == nil {
		t.Fatal("registration from another origin accepted")
	}
}
