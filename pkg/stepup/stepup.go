// SPDX-License-Identifier: BUSL-1.1

// Package stepup is the password step-up for actions that change the host
// rather than the product's own configuration (msn-owner-decisions §29,
// niac-go ADR 0010). An administrator who is already signed in re-enters the
// password; the product gets a random token bound to that browser session,
// valid for [Lifetime] and spent on its first redemption, matching or not. A
// stolen session cookie alone then cannot run a host action.
//
// The password check is the sign-in guard's ([lockout.Guard.CheckPassword]),
// so a wrong password counts toward the same account lock as a failed
// sign-in; a product with several accounts supplies its own check through
// [Store.GrantVerified], so the failure counts on that user's lock instead.
// Who may present what:
//
//   - a browser session needs a token for every guarded request;
//   - the product's local command-line credential ([session.KindLocal])
//     passes without one: reading it already takes the daemon's account or
//     root on the host, the proof sudo asks for;
//   - anything else, an API token included, is refused: it has no password
//     to re-enter, and automation must not change the host unattended.
//
// Mechanism only. Which routes need a step-up, the header name, the error
// copy and the audit records stay in the product. Grants live in memory, so a
// restart ends every outstanding token along with every session.
package stepup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/lockout"
	"github.com/MustardSeedNetworks/roots/pkg/session"
)

// Lifetime is how long a token stays redeemable: long enough to confirm a
// dialog, short enough that a token left in memory is soon useless.
const Lifetime = 5 * time.Minute

// tokenBytes is the token's entropy: 256 bits.
const tokenBytes = 32

var (
	// ErrRequired: a guarded request from a browser session carried no
	// token, or one that is unknown, expired, already spent or minted for
	// another session. The product asks for the password again.
	ErrRequired = errors.New("stepup: re-enter the password to confirm this action")
	// ErrBrowserOnly: the caller is not a signed-in browser session (an API
	// token, or no session at all), so it has no password to re-enter.
	ErrBrowserOnly = errors.New("stepup: only a signed-in browser session can confirm with a password")
)

type grant struct {
	sessionID string
	expires   time.Time
}

// Store holds the outstanding grants.
type Store struct {
	guard *lockout.Guard
	now   func() time.Time

	mu     sync.Mutex
	grants map[[sha256.Size]byte]grant
}

// New returns a store that checks passwords through guard, the product's
// sign-in guard. now is the clock; time.Now when nil. guard may be nil for a
// product that checks passwords itself and grants only through
// [Store.GrantVerified]; [Store.Grant] needs it.
func New(guard *lockout.Guard, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{guard: guard, now: now, grants: make(map[[sha256.Size]byte]grant)}
}

// Grant checks plaintext against hash, the account's stored password hash,
// for the browser session c and returns a token for one guarded request and
// when it stops being accepted. client identifies the caller as the product's
// rate limiter does. Refusals are [ErrBrowserOnly], or the guard's
// [lockout.ErrInvalidCredentials], [lockout.ErrLocked] or [lockout.ErrBusy].
// A correct password does not clear the failure count: a step-up is not a
// completed sign-in, and clearing the shared count would let an
// administrator's step-ups forgive someone else's concurrent wrong passwords
// or second-factor codes at the sign-in page. The next completed sign-in
// clears it. Grant panics on a store built with a nil guard.
func (s *Store) Grant(ctx context.Context, client string, c session.Claims, hash, plaintext string) (string, time.Time, error) {
	return s.GrantVerified(ctx, c, func(ctx context.Context) error {
		return s.guard.CheckPassword(ctx, client, true, hash, plaintext)
	})
}

// GrantVerified is [Store.Grant] for a product whose password check is its
// own: a product with several accounts keeps each account's failure count
// where its sign-in does, which the guard's single-account counter cannot.
// verify re-checks the password of the user c names and counts a failure
// toward that user's lock exactly as a failed sign-in does; like Grant, a
// success must not clear that count. verify must check c's own user, never
// a name taken from the request: the grant is bound to c's session, not to
// whichever account verify checked. It must also bound concurrent password
// hashing (for example with [lockout.Guard.Hash]) and honour ctx, which
// Grant gets from the guard. verify runs only for a browser session and
// before any token exists; an error from it is returned as it is and mints
// nothing.
func (s *Store) GrantVerified(
	ctx context.Context, c session.Claims, verify func(context.Context) error,
) (string, time.Time, error) {
	if c.Kind != session.KindBrowser || c.SessionID == "" {
		return "", time.Time{}, ErrBrowserOnly
	}
	if err := verify(ctx); err != nil {
		return "", time.Time{}, err
	}
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("stepup: generate the token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	expires := now.Add(Lifetime)

	s.mu.Lock()
	defer s.mu.Unlock()
	for key, g := range s.grants {
		if !now.Before(g.expires) {
			delete(s.grants, key)
		}
	}
	s.grants[key(token)] = grant{sessionID: c.SessionID, expires: expires}
	return token, expires, nil
}

// Redeem authorizes one guarded request from c. The local credential passes
// without a token; a browser session spends token, which is removed on any
// attempt so it can never be tried twice; anything else is [ErrBrowserOnly].
func (s *Store) Redeem(c session.Claims, token string) error {
	switch c.Kind {
	case session.KindLocal:
		return nil
	case session.KindBrowser:
	default:
		return ErrBrowserOnly
	}
	if token == "" || c.SessionID == "" {
		return ErrRequired
	}
	k := key(token)
	s.mu.Lock()
	g, ok := s.grants[k]
	delete(s.grants, k)
	s.mu.Unlock()
	if !ok || g.sessionID != c.SessionID || !s.now().Before(g.expires) {
		return ErrRequired
	}
	return nil
}

// Require guards a handler whose mutating methods change the host. GET, HEAD
// and OPTIONS pass. Otherwise authenticate names the request's session (an
// error means none: an API token, or no credential); the token is read from
// header and spent whether or not the action then succeeds. A refusal goes to
// refuse with [ErrBrowserOnly] or [ErrRequired], for the product to write in
// its own error shape and audit. [session.ErrUnavailable] is passed on as it
// is: the session goes on and the token is not spent, so answer 503.
func (s *Store) Require(
	header string,
	authenticate func(*http.Request) (session.Claims, error),
	refuse func(http.ResponseWriter, *http.Request, error),
) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			c, err := authenticate(r)
			if errors.Is(err, session.ErrUnavailable) {
				refuse(w, r, err)
				return
			}
			if err != nil {
				refuse(w, r, ErrBrowserOnly)
				return
			}
			if err = s.Redeem(c, r.Header.Get(header)); err != nil {
				refuse(w, r, err)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// key is the map key for a token: its SHA-256, so the store never holds a
// redeemable value and a lookup leaks nothing through timing.
func key(token string) [sha256.Size]byte {
	return sha256.Sum256([]byte(token))
}
