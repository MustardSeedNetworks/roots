// SPDX-License-Identifier: BUSL-1.1

package passkey

import (
	"net/http"
	"strings"
	"testing"
)

var (
	loginScope    = CookieScope{Purpose: Login, Name: "msn_passkey_login", Path: "/api/v1/auth/passkey/login/finish"}
	recoveryScope = CookieScope{Purpose: Recovery, Name: "msn_passkey_login", Path: "/api/v1/auth/passkey/login/finish"}
	registerScope = CookieScope{Purpose: Registration, Name: "msn_passkey_register", Path: "/api/v1/auth/passkey/register/finish"}
)

// sent is the request header a browser sends back with cookie.
func sent(cookie *http.Cookie) http.Header {
	return http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}}
}

func assertCeremonyCookie(t *testing.T, cookie *http.Cookie, scope CookieScope, maxAge int) {
	t.Helper()
	if cookie.Name != scope.Name || cookie.Path != scope.Path || cookie.MaxAge != maxAge ||
		!cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie = %+v", cookie)
	}
}

func TestCeremonyBeginFinish(t *testing.T) {
	t.Parallel()
	store := NewStore()
	cookie, err := store.Begin(loginSession(t), "", loginScope)
	if err != nil {
		t.Fatal(err)
	}
	assertCeremonyCookie(t, cookie, loginScope, int(CeremonyTimeout.Seconds()))
	if _, secret, ok := strings.Cut(cookie.Value, "."); !ok || len(secret) < 43 {
		t.Fatalf("cookie value %q carries no browser secret", cookie.Value)
	}

	if _, spent, ok := store.Finish(sent(cookie), "", loginScope); !ok {
		t.Fatal("finish refused its own ceremony")
	} else {
		assertCeremonyCookie(t, spent, loginScope, -1)
	}
	if _, spent, ok := store.Finish(sent(cookie), "", loginScope); ok {
		t.Fatal("a ceremony finished twice")
	} else {
		assertCeremonyCookie(t, spent, loginScope, -1)
	}
}

func TestCeremonyFinishRefusals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		request func(cookie *http.Cookie) http.Header
		scope   CookieScope
	}{
		{"no cookie", func(*http.Cookie) http.Header { return http.Header{} }, loginScope},
		{"no secret", func(c *http.Cookie) http.Header {
			id, _, _ := strings.Cut(c.Value, ".")
			return http.Header{"Cookie": {c.Name + "=" + id}}
		}, loginScope},
		{"another browser's secret", func(c *http.Cookie) http.Header {
			id, _, _ := strings.Cut(c.Value, ".")
			return http.Header{"Cookie": {c.Name + "=" + id + "." + strings.Repeat("A", 43)}}
		}, loginScope},
		{"another purpose", sent, recoveryScope},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewStore()
			cookie, err := store.Begin(loginSession(t), "", loginScope)
			if err != nil {
				t.Fatal(err)
			}
			if _, spent, ok := store.Finish(tc.request(cookie), "", tc.scope); ok {
				t.Fatal("finished a ceremony it was not bound to")
			} else {
				assertCeremonyCookie(t, spent, tc.scope, -1)
			}
		})
	}
}

func TestCeremonyRegistrationIsBoundToTheAccount(t *testing.T) {
	t.Parallel()
	account := string(testUser{}.WebAuthnID())
	store := NewStore()
	if _, err := store.Begin(mustRegistration(t), "", registerScope); err == nil {
		t.Fatal("began a registration without its account")
	}
	cookie, err := store.Begin(mustRegistration(t), account, registerScope)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := store.Finish(sent(cookie), "another-account", registerScope); ok {
		t.Fatal("another account finished the registration")
	}
	cookie, err = store.Begin(mustRegistration(t), account, registerScope)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := store.Finish(sent(cookie), account, registerScope); !ok {
		t.Fatal("the account could not finish its registration")
	}
}

func TestCeremonyBeginRefusesSpentSession(t *testing.T) {
	t.Parallel()
	store := NewStore()
	session := loginSession(t)
	if _, err := store.Begin(session, "", loginScope); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Begin(session, "", loginScope); err == nil {
		t.Fatal("one session began two ceremonies")
	}
}

func mustRegistration(t *testing.T) Session {
	t.Helper()
	_, session, err := newTestService(t).BeginRegistration(testUser{})
	if err != nil {
		t.Fatal(err)
	}
	return *session
}
