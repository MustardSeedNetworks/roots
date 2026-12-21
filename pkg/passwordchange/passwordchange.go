// SPDX-License-Identifier: BUSL-1.1

// Package passwordchange is the signed-in administrator's password change for
// a single-account product whose account lives in [credstore].
//
// [Changer.Change] checks the current password through the sign-in
// [lockout.Guard], so a wrong one counts toward the same lock as a failed
// sign-in. It applies [passwordpolicy], hashes under the guard's caps and
// writes the hash. Changing the hash moves the account epoch, which ends every
// session. The changer then revokes them at once and opens a new session for
// the caller, so the operator who changed the password stays signed in and
// nobody else does.
//
// [ErrSignInAgain] is not a failure: the password changed. A product answers
// it as a success that clears the caller's session cookies and sends them to
// sign-in, never as a server error.
//
// Mechanism only. The route, CSRF, rate limit, error shape, copy and audit
// records stay in the product.
package passwordchange

import (
	"context"
	"errors"
	"fmt"

	"github.com/MustardSeedNetworks/roots/pkg/credstore"
	"github.com/MustardSeedNetworks/roots/pkg/lockout"
	"github.com/MustardSeedNetworks/roots/pkg/password"
	"github.com/MustardSeedNetworks/roots/pkg/passwordpolicy"
	"github.com/MustardSeedNetworks/roots/pkg/session"
)

var (
	// ErrBrowserOnly: the caller is not a signed-in browser session. The
	// local command-line credential and API tokens have no password to
	// re-enter, and only a browser session can be handed a new one.
	ErrBrowserOnly = errors.New("passwordchange: only a signed-in browser session can change the password")

	// ErrWrongPassword: the current password did not match. It counted
	// toward the sign-in lock.
	ErrWrongPassword = errors.New("passwordchange: current password is wrong")

	// ErrLocked: password checks are refused while the account is locked.
	ErrLocked = lockout.ErrLocked

	// ErrBusy: no hashing slot was free; the caller may retry shortly.
	ErrBusy = lockout.ErrBusy

	// ErrPolicy: the new password was refused. The error also wraps either a
	// *[passwordpolicy.Rejection], read with errors.As, or [ErrSamePassword].
	// Either way the fault is the new password's.
	ErrPolicy = errors.New("passwordchange: new password refused")

	// ErrSamePassword: the new password is the current one.
	ErrSamePassword = errors.New("passwordchange: new password is the current password")

	// ErrConcurrent: the password changed between the check and the write,
	// so this change was not applied.
	ErrConcurrent = errors.New("passwordchange: password changed by another request")

	// ErrSignInAgain: the password was changed and every session ended, but
	// no new session could be opened for the caller. The change stands; the
	// operator signs in with the new password.
	ErrSignInAgain = errors.New("passwordchange: password changed; sign in again")
)

// Store is where the account lives. *[credstore.Store] is one. A product that
// keeps a working copy of the account (its epoch, its hash) wraps the store so
// that Update returns only once that copy holds the written account: the
// session manager's Epoch source reads it right after.
type Store interface {
	Account() (credstore.Account, error)
	Update(fn func(*credstore.Account) error) error
}

// Changer holds the product's wiring. Every field but UserInputs and Breach is
// required.
type Changer struct {
	// Guard is the product's sign-in guard.
	Guard *lockout.Guard
	// Store holds the account.
	Store Store
	// Sessions is the product's session manager. Its Epoch source must see
	// what Store.Update wrote, so the new session carries the new epoch.
	Sessions *session.Manager
	// UserInputs are strings the password should not contain besides the
	// username, which is always added: the product name, the host name.
	UserInputs []string
	// Breach is the optional breach lookup; nil makes no network request.
	Breach passwordpolicy.BreachChecker
}

// Change replaces the password of the account c is signed in to and returns
// the caller's new session, for the product to set as cookies. client
// identifies the caller the way the product's rate limiter does.
//
// Refusals are [ErrBrowserOnly], [ErrWrongPassword], [ErrLocked], [ErrBusy],
// [ErrPolicy] or [ErrConcurrent], and they write nothing and end no session.
// [ErrSignInAgain] means the change stands but the caller has no session. Any
// other error is the store's, and nothing was written. A
// successful change, like a step-up, does not clear the sign-in failure count:
// it is not a completed sign-in.
func (ch *Changer) Change(ctx context.Context, client string, c session.Claims, current, next string) (session.Tokens, error) {
	if c.Kind != session.KindBrowser {
		return session.Tokens{}, ErrBrowserOnly
	}
	acct, err := ch.Store.Account()
	if err != nil {
		return session.Tokens{}, err
	}
	isAccount := c.Username == acct.Username
	switch err := ch.Guard.CheckPassword(ctx, client, isAccount, acct.PasswordHash, current); {
	case errors.Is(err, lockout.ErrInvalidCredentials):
		return session.Tokens{}, ErrWrongPassword
	case err != nil:
		return session.Tokens{}, err
	}
	if next == current {
		return session.Tokens{}, fmt.Errorf("%w: %w", ErrPolicy, ErrSamePassword)
	}
	inputs := append([]string{acct.Username}, ch.UserInputs...)
	if _, err := passwordpolicy.Check(ctx, next, passwordpolicy.Context{UserInputs: inputs, Breach: ch.Breach}); err != nil {
		return session.Tokens{}, fmt.Errorf("%w: %w", ErrPolicy, err)
	}

	var hash string
	if err := ch.Guard.Hash(ctx, client, func() (err error) {
		hash, err = password.Hash(next)
		return err
	}); err != nil {
		return session.Tokens{}, err
	}
	if err := ch.Store.Update(func(a *credstore.Account) error {
		if a.PasswordHash != acct.PasswordHash {
			return ErrConcurrent
		}
		a.PasswordHash = hash
		return nil
	}); err != nil {
		return session.Tokens{}, err
	}

	// The update moved the epoch, so every older token already fails; this
	// ends them now and drops pending second-factor steps. Start reads the
	// epoch afresh, after the update, so the caller's new session survives.
	ch.Sessions.RevokeAccount(acct.Username)
	tok, err := ch.Sessions.Start(acct.Username)
	if err != nil {
		return session.Tokens{}, fmt.Errorf("%w: %w", ErrSignInAgain, err)
	}
	return tok, nil
}
