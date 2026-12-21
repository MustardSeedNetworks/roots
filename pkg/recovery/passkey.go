// SPDX-License-Identifier: BUSL-1.1

package recovery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"sync"
	"time"
)

// Passkey recovery is "Forgot password" on the sign-in page for an account
// with a passkey (owner decision, 2026-12-17: passkey only; TOTP alone never
// recovers, or the TOTP secret would be worth as much as the password).
//
//  1. POST /api/v1/recovery/passkey/begin starts a discoverable ceremony the
//     product adds to its passkey.Store with Purpose passkey.Recovery, bound
//     to the browser cookie.
//  2. POST /api/v1/recovery/passkey/finish takes it back with the same
//     purpose, verifies the assertion and calls [Grants.Issue] for the
//     account it resolves. The answer is a [PasskeyGrant]; no session is made.
//  3. POST /api/v1/recovery/passkey/complete takes a [PasskeyCompleteRequest]
//     and calls [Grants.Redeem], whose apply sets the new hash.
//
// auth-ui's PasskeyRecovery page relies on these answers: finish refuses a
// passkey no account holds with 401; complete answers [ErrNoGrant] with 401
// and a password the policy rejects with 400 and field "password".
//
// Rate-limit begin, finish and complete with the product's auth limiter, log
// a completed recovery as authlog.EventRecovery and a refused one as
// auth.forbidden. Unlike file-trigger recovery the account keeps its TOTP and
// passkeys, since the user has just proved one; apply must still end every
// session (the credential store's epoch bump on a hash change does this) and
// clear the product's passkey.Store. File-trigger recovery stays the fallback
// for an account with no passkey or a lost one.

// GrantTTL is how long a passkey proof lets the browser set a new password.
const GrantTTL = 5 * time.Minute

// maxGrants bounds outstanding grants; each needs a verified passkey, so the
// bound only stops a holder of many passkeys from growing the map.
const maxGrants = 256

var (
	// ErrNoGrant means the grant is unknown, spent, expired or was issued
	// to another browser. The browser proves the passkey again.
	ErrNoGrant = errors.New("recovery: passkey proof missing or expired; sign in with the passkey again")

	// ErrGrantCapacity means too many grants are outstanding.
	ErrGrantCapacity = errors.New("recovery: too many passkey recoveries in progress")
)

// PasskeyGrant is the body of POST /api/v1/recovery/passkey/finish.
type PasskeyGrant struct {
	Grant     string    `json:"grant"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// PasskeyCompleteRequest is the body of POST /api/v1/recovery/passkey/complete.
type PasskeyCompleteRequest struct {
	Grant    string `json:"grant"`
	Password string `json:"password"`
}

// ApplyFor sets the new password for the account the passkey proved. Like
// [Apply] it runs the password policy and the hash, under lockout.Guard.Hash,
// and writes durably; unlike it, it keeps the account's second factors. An
// error, a rejected password included, leaves the grant usable until it
// expires.
type ApplyFor func(ctx context.Context, accountID string) error

type grant struct {
	account string
	browser [32]byte
	expires time.Time
}

// Grants holds the grants passkey proofs earn. They live in memory only: a
// restart drops them and the user proves the passkey again.
type Grants struct {
	mu      sync.Mutex
	pending map[[32]byte]grant
}

// NewGrants creates an empty grant store.
func NewGrants() *Grants {
	return &Grants{pending: make(map[[32]byte]grant)}
}

// Issue records a grant for accountID, bound to the browser cookie value that
// carried the passkey ceremony. Call it only after the assertion verified.
func (g *Grants) Issue(accountID, browser string) (PasskeyGrant, error) {
	if accountID == "" || browser == "" {
		return PasskeyGrant{}, ErrNoGrant
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	g.expire(now)
	if len(g.pending) >= maxGrants {
		return PasskeyGrant{}, ErrGrantCapacity
	}
	token := rand.Text()
	expires := now.Add(GrantTTL)
	g.pending[sha256.Sum256([]byte(token))] = grant{account: accountID, browser: sha256.Sum256([]byte(browser)), expires: expires}
	return PasskeyGrant{Grant: token, ExpiresAt: expires.UTC()}, nil
}

// Redeem spends the grant from the same browser by calling apply for its
// account. The grant is held out of the store while apply runs, so two
// concurrent requests cannot both use it, and goes back only if apply fails
// before it expires.
func (g *Grants) Redeem(ctx context.Context, token, browser string, apply ApplyFor) error {
	key := sha256.Sum256([]byte(token))
	g.mu.Lock()
	entry, ok := g.pending[key]
	if ok {
		delete(g.pending, key)
	}
	now := time.Now()
	g.mu.Unlock()
	browserHash := sha256.Sum256([]byte(browser))
	if !ok || !now.Before(entry.expires) {
		return ErrNoGrant
	}
	if subtle.ConstantTimeCompare(entry.browser[:], browserHash[:]) != 1 {
		g.restore(key, entry)
		return ErrNoGrant
	}
	if err := apply(ctx, entry.account); err != nil {
		g.restore(key, entry)
		return err
	}
	return nil
}

// Clear drops every grant, for a file-trigger recovery or a password change
// made some other way.
func (g *Grants) Clear() {
	g.mu.Lock()
	defer g.mu.Unlock()
	clear(g.pending)
}

func (g *Grants) restore(key [32]byte, entry grant) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if time.Now().Before(entry.expires) {
		g.pending[key] = entry
	}
}

func (g *Grants) expire(now time.Time) {
	for key, entry := range g.pending {
		if !now.Before(entry.expires) {
			delete(g.pending, key)
		}
	}
}
