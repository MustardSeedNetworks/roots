// SPDX-License-Identifier: BUSL-1.1

package session_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/MustardSeedNetworks/roots/pkg/csrf"
	"github.com/MustardSeedNetworks/roots/pkg/session"
)

func (f *fixture) local(t *testing.T) session.Local {
	t.Helper()
	l, err := f.m.IssueLocal("admin")
	if err != nil {
		t.Fatalf("IssueLocal: %v", err)
	}
	return l
}

func TestLocal_AuthenticatesAsLocalForItsLifetime(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	l := f.local(t)
	if want := f.clock.Now().Add(session.LocalTTL); !l.Expires.Equal(want) {
		t.Errorf("Expires = %v, want %v", l.Expires, want)
	}
	// Past the browser access lifetime and the browser session lifetime
	// alike, the local credential still works; it is not refreshed.
	f.clock.Advance(session.LocalTTL - time.Second)
	c, err := f.m.Authenticate(l.Token)
	if err != nil || c.Kind != session.KindLocal || c.Username != "admin" {
		t.Fatalf("Authenticate = %+v, %v", c, err)
	}
	f.clock.Advance(time.Second)
	if f.valid(l.Token) {
		t.Fatal("local credential outlived LocalTTL")
	}
}

func TestLocal_EndsWithTheAccount(t *testing.T) {
	t.Parallel()
	t.Run("epoch change", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		l := f.local(t)
		f.epoch.Add(1)
		if f.valid(l.Token) {
			t.Fatal("local credential survived an epoch change")
		}
	})
	t.Run("account gone", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		l := f.local(t)
		f.epoch.Store(0)
		if f.valid(l.Token) {
			t.Fatal("local credential accepted without an account")
		}
		if _, err := f.m.IssueLocal("admin"); !errors.Is(err, session.ErrNoEpoch) {
			t.Fatalf("IssueLocal = %v, want ErrNoEpoch", err)
		}
	})
	t.Run("RevokeAll", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		l := f.local(t)
		key := csrf.SessionKey(l.Token)
		if _, err := f.csrf.Generate(key); err != nil {
			t.Fatal(err)
		}
		f.m.RevokeAll()
		if f.valid(l.Token) {
			t.Fatal("local credential survived RevokeAll")
		}
		if f.csrf.Validate(key, "anything") == nil {
			t.Fatal("CSRF entry survived RevokeAll")
		}
	})
	t.Run("Revoke by session id", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		l := f.local(t)
		c, err := f.m.Authenticate(l.Token)
		if err != nil {
			t.Fatal(err)
		}
		f.m.Revoke(c.SessionID)
		if f.valid(l.Token) {
			t.Fatal("local credential survived Revoke")
		}
	})
}

// A republish keeps the credential before it, so a command mid-run is not cut
// off, and ends the one before that along with its CSRF entry.
func TestLocal_KeepsTwo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.local(t)
	key := csrf.SessionKey(first.Token)
	if _, err := f.csrf.Generate(key); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Second)
	second := f.local(t)
	if !f.valid(first.Token) || !f.valid(second.Token) {
		t.Fatal("a republish ended the credential before it")
	}
	f.clock.Advance(time.Second)
	third := f.local(t)
	if f.valid(first.Token) {
		t.Fatal("more than two local credentials kept")
	}
	if f.csrf.Validate(key, "anything") == nil {
		t.Fatal("the dropped credential's CSRF entry survived")
	}
	if !f.valid(second.Token) || !f.valid(third.Token) {
		t.Fatal("the wrong local credential was dropped")
	}
}

// Browser logins and the local credential do not evict each other.
func TestLocal_SeparateFromTheBrowserCap(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	l := f.local(t)
	f.clock.Advance(time.Second)
	oldest := f.start(t)
	f.clock.Advance(time.Second)
	for range session.MaxAccountSessions {
		f.start(t)
		f.clock.Advance(time.Millisecond)
	}
	if !f.valid(l.Token) {
		t.Fatal("browser logins evicted the local credential")
	}
	if f.valid(oldest.Access) {
		t.Fatal("the browser cap did not drop the oldest browser session")
	}

	browser := f.start(t)
	for range session.MaxLocal + 1 {
		f.local(t)
	}
	if !f.valid(browser.Access) {
		t.Fatal("a local republish evicted a browser session")
	}
}

func TestLocal_IsNotABrowserSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	l := f.local(t)

	if _, err := f.m.Refresh(l.Token); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("Refresh accepted a local credential: %v", err)
	}
	if _, err := f.m.PendingUser(l.Token); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("PendingUser accepted a local credential: %v", err)
	}

	// Logout does not end the daemon's own credential.
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/logout", nil)
	r.Header.Set("Authorization", "Bearer "+l.Token)
	if got := f.m.Logout(httptest.NewRecorder(), r); got != "" {
		t.Errorf("Logout ended a local credential for %q", got)
	}
	if !f.valid(l.Token) {
		t.Fatal("Logout ended the local credential")
	}

	// It arrives as a bearer and keys CSRF the same way an access token does.
	if tok, ok := f.m.AccessToken(r); !ok || tok != l.Token {
		t.Fatal("AccessToken did not read the local bearer")
	}
	if key, ok := f.m.CSRFKey(r); !ok || key != csrf.SessionKey(l.Token) {
		t.Fatal("CSRF key is not sha256 of the local credential")
	}
}

// A correctly signed token whose kind claim disagrees with its session is
// refused in both directions.
func TestLocal_KindClaimMustMatchTheSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	browser := f.start(t)
	local := f.local(t)
	bc, err := f.m.Authenticate(browser.Access)
	if err != nil {
		t.Fatal(err)
	}
	lc, err := f.m.Authenticate(local.Token)
	if err != nil {
		t.Fatal(err)
	}
	now := f.clock.Now()
	mint := func(sid, kind string) string {
		claims := jwt.MapClaims{
			"iss": issuer, "sub": "admin", "sid": sid, "epoch": 1,
			"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		}
		if kind != "" {
			claims["knd"] = kind
		}
		tok, signErr := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(f.key)
		if signErr != nil {
			t.Fatal(signErr)
		}
		return tok
	}
	tests := []struct {
		name  string
		token string
		ok    bool
	}{
		{"browser session, no kind", mint(bc.SessionID, ""), true},
		{"browser session claiming local", mint(bc.SessionID, "local"), false},
		{"local session, local kind", mint(lc.SessionID, "local"), true},
		{"local session claiming browser", mint(lc.SessionID, ""), false},
		{"unknown kind", mint(bc.SessionID, "admin"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := f.valid(tt.token); got != tt.ok {
				t.Fatalf("valid = %v, want %v", got, tt.ok)
			}
		})
	}
}

// The auth layer's check: a local credential is a bearer, never a cookie.
func TestAuthenticateRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	browser := f.start(t)
	local := f.local(t)

	tests := []struct {
		name    string
		cookie  string
		bearer  string
		want    session.Kind
		wantErr error
	}{
		{name: "browser cookie", cookie: browser.Access, want: session.KindBrowser},
		{name: "browser bearer", bearer: browser.Access, want: session.KindBrowser},
		{name: "local bearer", bearer: local.Token, want: session.KindLocal},
		{name: "local credential in the cookie", cookie: local.Token, wantErr: session.ErrInvalidToken},
		{
			name: "local cookie is not rescued by a bearer", cookie: local.Token, bearer: browser.Access,
			wantErr: session.ErrInvalidToken,
		},
		{name: "forged bearer", bearer: "not.a.jwt", wantErr: session.ErrInvalidToken},
		{name: "nothing", wantErr: session.ErrNoToken},
		{name: "empty bearer", bearer: " ", wantErr: session.ErrInvalidToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			if tt.cookie != "" {
				r.AddCookie(browserCookie("_access", tt.cookie))
			}
			if tt.bearer != "" {
				r.Header.Set("Authorization", "Bearer "+tt.bearer)
			}
			c, err := f.m.AuthenticateRequest(r)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("AuthenticateRequest = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil || c.Kind != tt.want {
				t.Fatalf("AuthenticateRequest = %+v, %v; want kind %v", c, err, tt.want)
			}
		})
	}
}
