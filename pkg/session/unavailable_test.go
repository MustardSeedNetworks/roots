// SPDX-License-Identifier: BUSL-1.1

package session_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/session"
)

func wantUnavailable(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, session.ErrUnavailable) || !errors.Is(err, errLocked) || errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("%s = %v, want ErrUnavailable with its cause", what, err)
	}
}

// TestUnavailable_EndsNothing: while the account cannot be read every request
// is refused, and afterwards the same session goes on.
func TestUnavailable_EndsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok, local := f.start(t), f.local(t)
	before, err := f.m.Authenticate(tok.Access)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	r.AddCookie(browserCookie("_refresh", tok.Refresh))

	f.unreadable.Store(true)
	_, err = f.m.Authenticate(tok.Access)
	wantUnavailable(t, "Authenticate", err)
	_, err = f.m.Authenticate(local.Token)
	wantUnavailable(t, "Authenticate with the local credential", err)
	_, err = f.m.Refresh(tok.Refresh)
	wantUnavailable(t, "Refresh", err)
	w := httptest.NewRecorder()
	_, err = f.m.RefreshCookies(w, r)
	wantUnavailable(t, "RefreshCookies", err)
	if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("the refusal set cookies: %v", got)
	}
	if !f.m.Renewable(r) {
		t.Error("not worth renewing while the account cannot be read")
	}
	_, err = f.m.Start("admin")
	wantUnavailable(t, "Start", err)
	_, err = f.m.IssueLocal("admin")
	wantUnavailable(t, "IssueLocal", err)

	f.unreadable.Store(false)
	if !f.valid(tok.Access) || !f.valid(local.Token) {
		t.Error("a credential did not survive")
	}
	renewed, err := f.m.Refresh(tok.Refresh)
	if err != nil {
		t.Fatalf("the refresh token did not survive: %v", err)
	}
	after, err := f.m.Authenticate(renewed.Access)
	if err != nil || after.SessionID != before.SessionID {
		t.Errorf("renewed into %+v, %v, want session %s", after, err, before.SessionID)
	}
}

// What is wrong with the token itself is said even then: such a page has to
// sign in, not wait.
func TestUnavailable_DoesNotCoverForABadToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ended := f.start(t)
	f.m.Revoke(f.id(t, ended.Access))
	f.unreadable.Store(true)
	for name, err := range map[string]error{
		"ended session": func() error { _, err := f.m.Authenticate(ended.Access); return err }(),
		"no token":      func() error { _, err := f.m.Authenticate("nonsense"); return err }(),
		"refresh":       func() error { _, err := f.m.Refresh(ended.Refresh); return err }(),
	} {
		if !errors.Is(err, session.ErrInvalidToken) {
			t.Errorf("%s: %v, want ErrInvalidToken", name, err)
		}
	}
}

func TestUnavailable_SecondFactor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.begin(t)
	f.unreadable.Store(true)
	_, err := f.m.BeginSecondFactor("admin")
	wantUnavailable(t, "BeginSecondFactor", err)
	_, err = f.m.PendingUser(p.Token)
	wantUnavailable(t, "PendingUser", err)
	verified := false
	_, err = f.m.FinishSecondFactor(p.Token, func(string) error { verified = true; return nil })
	wantUnavailable(t, "FinishSecondFactor", err)
	if verified {
		t.Error("the code was checked, so a retry would be a second guess")
	}

	f.unreadable.Store(false)
	// From the check of the code on, the token is spent whatever happens.
	_, err = f.m.FinishSecondFactor(p.Token, func(string) error { f.unreadable.Store(true); return nil })
	wantUnavailable(t, "FinishSecondFactor, unreadable after the check", err)
	f.unreadable.Store(false)
	if _, err = f.m.FinishSecondFactor(p.Token, accept); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("a token whose code was checked was redeemed again: %v", err)
	}
}

func TestEpoch_IsGivenATimeLimit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	m, err := session.New(session.Config{
		Key: f.key, Issuer: issuer, CookiePrefix: prefix, Lifetime: lifetime, CSRF: f.csrf,
		Epoch: func(ctx context.Context, _ string) (uint64, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("no deadline")
			}
			return 1, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start("admin"); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) id(t *testing.T, access string) string {
	t.Helper()
	c, err := f.m.Authenticate(access)
	if err != nil {
		t.Fatal(err)
	}
	return c.SessionID
}
