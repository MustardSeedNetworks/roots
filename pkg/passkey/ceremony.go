// SPDX-License-Identifier: BUSL-1.1

package passkey

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strings"
	"time"
)

// CeremonyTimeout is how long a ceremony may take, from its challenge to the
// authenticator's answer. A ceremony cookie lives no longer than that.
const CeremonyTimeout = 5 * time.Minute

// browserSecretBytes is the random secret a ceremony cookie carries.
const browserSecretBytes = 32

// CookieScope is the cookie that carries one purpose's ceremony: its name,
// and the path of the one route that finishes it, so it travels with no
// other request. The product chooses both.
type CookieScope struct {
	Purpose Purpose
	Name    string
	Path    string
}

// Begin keeps session in the store under a fresh random browser secret and
// returns the cookie to set, which carries only "<ceremony id>.<secret>".
// For registration, account is the WebAuthn user handle and signedIn the ID of
// the browser session that passed the step-up; both are empty for sign-in and
// recovery. Set the cookie with http.SetCookie, or add its String() to a
// Set-Cookie header where there is no ResponseWriter.
func (s *Store) Begin(session Session, account, signedIn string, scope CookieScope) (*http.Cookie, error) {
	if (scope.Purpose == Registration) != (signedIn != "") {
		return nil, ErrInvalidSession
	}
	secret := make([]byte, browserSecretBytes)
	_, _ = rand.Read(secret) // crypto/rand.Read never returns an error
	browser := base64.RawURLEncoding.EncodeToString(secret)
	id, err := s.Add(session, ceremonyBinding(browser, account, signedIn, scope))
	if err != nil {
		return nil, err
	}
	return scope.cookie(id+"."+browser, int(CeremonyTimeout.Seconds())), nil
}

// Finish consumes the ceremony that the request's cookie names, for the same
// purpose, account and browser session it was begun for. It also returns the cookie that
// expires the browser's copy, to set whatever the outcome: a ceremony is
// spent by its first finish, so a failed one needs a fresh challenge.
func (s *Store) Finish(request http.Header, account, signedIn string, scope CookieScope) (Session, *http.Cookie, bool) {
	spent := scope.cookie("", -1)
	cookie, err := (&http.Request{Header: request}).Cookie(scope.Name)
	if err != nil {
		return Session{}, spent, false
	}
	id, browser, ok := strings.Cut(cookie.Value, ".")
	if !ok {
		return Session{}, spent, false
	}
	session, ok := s.Take(id, ceremonyBinding(browser, account, signedIn, scope))
	return session, spent, ok
}

// ceremonyBinding ties a registration to the signed-in browser session as well
// as to the cookie's secret, so another session in the same browser cannot
// finish an enrolment it did not step up for.
func ceremonyBinding(browser, account, signedIn string, scope CookieScope) Binding {
	if signedIn != "" {
		browser += "." + signedIn
	}
	return Binding{Browser: browser, AccountID: account, Purpose: scope.Purpose}
}

func (c CookieScope) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     c.Name,
		Value:    value,
		Path:     c.Path,
		MaxAge:   maxAge,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
}
