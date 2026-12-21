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
	cookie, err := store.Begin(loginSession(t), "", "", loginScope)
	if err != nil {
		t.Fatal(err)
	}
	assertCeremonyCookie(t, cookie, loginScope, int(CeremonyTimeout.Seconds()))
	if _, secret, ok := strings.Cut(cookie.Value, "."); !ok || len(secret) < 43 {
		t.Fatalf("cookie value %q carries no browser secret", cookie.Value)
	}

	if _, spent, ok := store.Finish(sent(cookie), "", "", loginScope); !ok {
		t.Fatal("finish refused its own ceremony")
	} else {
		assertCeremonyCookie(t, spent, loginScope, -1)
	}
	if _, spent, ok := store.Finish(sent(cookie), "", "", loginScope); ok {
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
			cookie, err := store.Begin(loginSession(t), "", "", loginScope)
			if err != nil {
				t.Fatal(err)
			}
			if _, spent, ok := store.Finish(tc.request(cookie), "", "", tc.scope); ok {
				t.Fatal("finished a ceremony it was not bound to")
			} else {
				assertCeremonyCookie(t, spent, tc.scope, -1)
			}
		})
	}
}

func TestCeremonyRegistrationIsBoundToAccountAndSession(t *testing.T) {
	t.Parallel()
	const signedIn = "browser-session-a"
	account := string(testUser{}.WebAuthnID())
	for _, tc := range []struct {
		name     string
		account  string
		signedIn string
	}{
		{"another account", "another-account", signedIn},
		{"another browser session", account, "browser-session-b"},
		{"no browser session", account, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewStore()
			cookie, err := store.Begin(mustRegistration(t), account, signedIn, registerScope)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, ok := store.Finish(sent(cookie), tc.account, tc.signedIn, registerScope); ok {
				t.Fatal("finished a registration it did not begin")
			}
		})
	}
	t.Run("the account in the session that began it", func(t *testing.T) {
		t.Parallel()
		store := NewStore()
		cookie, err := store.Begin(mustRegistration(t), account, signedIn, registerScope)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, ok := store.Finish(sent(cookie), account, signedIn, registerScope); !ok {
			t.Fatal("the account could not finish its registration")
		}
	})
	t.Run("begin refuses a registration with no account or session", func(t *testing.T) {
		t.Parallel()
		store := NewStore()
		if _, err := store.Begin(mustRegistration(t), "", signedIn, registerScope); err == nil {
			t.Fatal("began a registration without its account")
		}
		if _, err := store.Begin(mustRegistration(t), account, "", registerScope); err == nil {
			t.Fatal("began a registration outside a browser session")
		}
	})
	t.Run("begin refuses a session on sign-in", func(t *testing.T) {
		t.Parallel()
		if _, err := NewStore().Begin(loginSession(t), "", signedIn, loginScope); err == nil {
			t.Fatal("bound a sign-in to a session")
		}
	})
}

func TestConfigFor(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, origin string
		port         int
		want         Config
		valid        bool
	}{
		{"public origin", "https://niac.msn.lab:8445", 8445,
			Config{RPID: "niac.msn.lab", Origin: "https://niac.msn.lab:8445", DisplayName: "NIAC"}, true},
		{"localhost on the bound port", "", 8445,
			Config{RPID: "localhost", Origin: "https://localhost:8445", DisplayName: "NIAC"}, true},
		{"localhost on 443", "", 443,
			Config{RPID: "localhost", Origin: "https://localhost", DisplayName: "NIAC"}, true},
		{"an IP host is refused, not replaced", "https://192.0.2.10:8445", 8445,
			Config{RPID: "192.0.2.10", Origin: "https://192.0.2.10:8445", DisplayName: "NIAC"}, false},
		{"plain HTTP is refused, not replaced", "http://niac.msn.lab", 8445,
			Config{RPID: "niac.msn.lab", Origin: "http://niac.msn.lab", DisplayName: "NIAC"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ConfigFor(tc.origin, tc.port, "NIAC")
			if got != tc.want {
				t.Fatalf("ConfigFor = %+v, want %+v", got, tc.want)
			}
			if _, err := New(got); (err == nil) != tc.valid {
				t.Fatalf("New: %v, want valid=%v", err, tc.valid)
			}
		})
	}
}

func TestCeremonyBeginRefusesSpentSession(t *testing.T) {
	t.Parallel()
	store := NewStore()
	session := loginSession(t)
	if _, err := store.Begin(session, "", "", loginScope); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Begin(session, "", "", loginScope); err == nil {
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
