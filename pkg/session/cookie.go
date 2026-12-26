// SPDX-License-Identifier: BUSL-1.1

package session

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/csrf"
)

// SetCookies sends the session cookies. Secure, HttpOnly and SameSite=Strict
// are fixed: the fleet serves HTTPS only, so no auth flow runs over plain
// HTTP, and none of the three is a knob.
func (m *Manager) SetCookies(w http.ResponseWriter, t Tokens) {
	http.SetCookie(w, m.cookie("access", t.Access, t.AccessExpires))
	http.SetCookie(w, m.cookie("refresh", t.Refresh, t.RefreshExpires))
}

// ClearCookies expires both session cookies.
func (m *Manager) ClearCookies(w http.ResponseWriter) {
	http.SetCookie(w, m.cookie("access", "", time.Unix(0, 0)))
	http.SetCookie(w, m.cookie("refresh", "", time.Unix(0, 0)))
}

func (m *Manager) cookie(kind, value string, expires time.Time) *http.Cookie {
	c := &http.Cookie{
		Name:     m.cfg.CookiePrefix + "_" + kind,
		Value:    value,
		Path:     "/",
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
	if value == "" {
		c.MaxAge = -1
	} else {
		c.Expires = expires
		c.MaxAge = max(int(expires.Sub(m.now()).Seconds()), 1)
	}
	return c
}

// AccessToken returns the request's access token: the cookie first, then an
// Authorization bearer for API clients.
func (m *Manager) AccessToken(r *http.Request) (string, bool) {
	if c, err := r.Cookie(m.cfg.CookiePrefix + "_access"); err == nil && c.Value != "" {
		return c.Value, true
	}
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && token != "" {
		return token, true
	}
	return "", false
}

// ErrNoToken is returned by [Manager.AuthenticateRequest] and
// [Manager.RefreshCookies] for a request that carries no token at all, so a
// product can say "sign in" rather than "your session is not valid".
var ErrNoToken = errors.New("session: no token")

// AuthenticateRequest verifies the request's access token, read the way
// [Manager.AccessToken] reads it, and is the check a product's auth layer
// should use. A token from the access cookie must be a browser session: the
// local credential is published for a command line that sends it as a
// bearer, and a copy planted in the cookie is refused with ErrInvalidToken.
func (m *Manager) AuthenticateRequest(r *http.Request) (Claims, error) {
	if c, err := r.Cookie(m.cfg.CookiePrefix + "_access"); err == nil && c.Value != "" {
		claims, authErr := m.Authenticate(c.Value)
		if authErr != nil {
			return Claims{}, authErr
		}
		if claims.Kind != KindBrowser {
			return Claims{}, ErrInvalidToken
		}
		return claims, nil
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return Claims{}, ErrNoToken
	}
	return m.Authenticate(token)
}

// RefreshToken returns the request's refresh token cookie.
func (m *Manager) RefreshToken(r *http.Request) (string, bool) {
	c, err := r.Cookie(m.cfg.CookiePrefix + "_refresh")
	if err != nil || c.Value == "" {
		return "", false
	}
	return c.Value, true
}

// RefreshCookies redeems the request's refresh cookie and sends the new pair,
// and is what a product's refresh route should call. A refusal leaves the
// cookies alone: the tabs share them, and by the time it arrives they can be
// the pair another tab, a sign-in or a password change was just given. So a
// cookie can outlive its session; ask [Manager.Renewable], not whether there is
// one. Answer [ErrRotated] 409 rather than 401, so the page tries again instead
// of showing sign-in, and [ErrUnavailable] 503. A browser must not sign out because a refresh was
// refused. A request with no refresh cookie gets [ErrNoToken].
func (m *Manager) RefreshCookies(w http.ResponseWriter, r *http.Request) (Tokens, error) {
	refresh, ok := m.RefreshToken(r)
	if !ok {
		return Tokens{}, ErrNoToken
	}
	tokens, err := m.Refresh(refresh)
	if err == nil {
		m.SetCookies(w, tokens)
	}
	return tokens, err
}

// Renewable reports whether the request's refresh cookie belongs to a live
// session, so a page can tell a session worth renewing from a dead cookie. It
// changes nothing and spends nothing. A token already spent counts while its
// session lives: only [Manager.Refresh] may judge its reuse. So does a session
// whose account cannot be read just now: renewing it says so.
func (m *Manager) Renewable(r *http.Request) bool {
	refresh, ok := m.RefreshToken(r)
	if !ok {
		return false
	}
	hash := hashToken(refresh)
	account, ok := m.refreshAccount(hash)
	if !ok {
		return false
	}
	epoch, err := m.epoch(account)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[m.refresh[hash]]
	return s != nil && (err != nil || epoch != 0 && epoch == s.epoch) && now.Before(s.expires)
}

// CSRFKey is the csrf.SessionKeyFunc for this manager's requests: the CSRF
// session key is sha256 of the access token, however it arrived. Use it with
// csrf.ProtectKeyed and for the endpoint that hands out CSRF tokens. A refresh
// replaces the access token, so the UI fetches a new CSRF token after one.
func (m *Manager) CSRFKey(r *http.Request) (string, bool) {
	token, ok := m.AccessToken(r)
	if !ok {
		return "", false
	}
	return csrf.SessionKey(token), true
}

// Logout ends the browser session named by the request's access or refresh
// token and clears the cookies. It returns the account the session belonged
// to, empty when the request named no live browser session; the cookies are
// cleared either way. A local credential is not ended here: it belongs to the
// daemon, and ending it would cut off every command on the host until the
// next republish.
func (m *Manager) Logout(w http.ResponseWriter, r *http.Request) string {
	defer m.ClearCookies(w)
	if access, ok := m.AccessToken(r); ok {
		if c, err := m.parse(access, false); err == nil {
			return m.revokeFor(c.SessionID)
		}
	}
	if refresh, ok := m.RefreshToken(r); ok {
		m.mu.Lock()
		id := m.refresh[hashToken(refresh)]
		m.mu.Unlock()
		return m.revokeFor(id)
	}
	return ""
}

func (m *Manager) revokeFor(sessionID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[sessionID]
	if s == nil || s.kind != KindBrowser {
		return ""
	}
	m.endLocked(s)
	return s.username
}
