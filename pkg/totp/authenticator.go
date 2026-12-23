// SPDX-License-Identifier: BUSL-1.1

package totp

import (
	"fmt"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/credstore"
)

// enrolmentTTL bounds how long a staged secret waits for its first code.
const enrolmentTTL = 10 * time.Minute

// Store is the part of *credstore.Store this package needs.
type Store interface {
	Account() (credstore.Account, error)
	Update(fn func(*credstore.Account) error) error
}

// Enrolment is what the UI shows while a secret is being enrolled.
type Enrolment struct {
	// Secret is the base32 secret for manual entry.
	Secret string
	// URI is the otpauth:// payload for the QR code.
	URI string
}

// Authenticator enrols, verifies and removes the TOTP secret of a
// single-account product's one account, kept in pkg/credstore. A product with
// many accounts keeps their secrets itself and verifies through a [Verifier].
// Create it with [New]; it is safe for concurrent use.
type Authenticator struct {
	store  Store
	issuer string
	now    func() time.Time
	codes  *Verifier

	mu sync.Mutex
	// staged is the one enrolment in progress, bound to the session that
	// began it.
	staged        string
	stagedSession string
	stagedAt      time.Time
}

// New returns an authenticator over store. issuer names the product in
// authenticator apps. now is the clock; time.Now when nil.
func New(store Store, issuer string, now func() time.Time) *Authenticator {
	if now == nil {
		now = time.Now
	}
	return &Authenticator{store: store, issuer: issuer, now: now, codes: NewVerifier(now)}
}

// Enabled reports whether the account has a TOTP secret.
func (a *Authenticator) Enabled() (bool, error) {
	acct, err := a.store.Account()
	if err != nil {
		return false, fmt.Errorf("totp: %w", err)
	}
	return acct.TOTPSecret != "", nil
}

// BeginEnrolment stages a new secret in memory for the browser session that
// asked, after the product's step-up, and returns what the UI needs. Nothing
// is stored until [Authenticator.ConfirmEnrolment] from the same session sees
// a valid code, so an abandoned enrolment leaves nothing behind. Beginning
// again replaces the staged secret.
func (a *Authenticator) BeginEnrolment(session string) (Enrolment, error) {
	if session == "" {
		return Enrolment{}, ErrNoEnrolment
	}
	acct, err := a.store.Account()
	if err != nil {
		return Enrolment{}, fmt.Errorf("totp: %w", err)
	}
	if acct.TOTPSecret != "" {
		return Enrolment{}, ErrAlreadyEnrolled
	}
	secret, err := NewSecret()
	if err != nil {
		return Enrolment{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.staged, a.stagedSession, a.stagedAt = secret, session, a.now()
	return Enrolment{Secret: secret, URI: ProvisioningURI(a.issuer, acct.Username, secret)}, nil
}

// ConfirmEnrolment stores the staged secret if session began it and code is
// valid for it. The enrolment is spent by the confirmation, and the code that
// confirms is spent like any other. Another session's confirmation is refused
// and leaves the enrolment in place. epoch is that of the session that asks
// (session.Claims): once the account's has moved on, the confirmation is
// credstore.ErrSessionEnded and nothing is stored.
func (a *Authenticator) ConfirmEnrolment(session string, epoch uint64, code string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.staged != "" && a.now().Sub(a.stagedAt) > enrolmentTTL {
		a.staged, a.stagedSession = "", ""
	}
	if a.staged == "" || session != a.stagedSession {
		return ErrNoEnrolment
	}
	if err := a.codes.Verify(a.staged, code); err != nil {
		return err
	}
	staged := a.staged
	err := a.store.Update(func(acct *credstore.Account) error {
		if err := acct.InSession(epoch); err != nil {
			return err
		}
		if acct.TOTPSecret != "" {
			return ErrAlreadyEnrolled
		}
		acct.TOTPSecret = staged
		return nil
	})
	if err != nil {
		return err
	}
	a.staged, a.stagedSession = "", ""
	return nil
}

// Verify checks a code against the stored secret. A code from a step already
// used, or an earlier one, is refused.
func (a *Authenticator) Verify(code string) error {
	acct, err := a.store.Account()
	if err != nil {
		return fmt.Errorf("totp: %w", err)
	}
	if acct.TOTPSecret == "" {
		return ErrNotEnrolled
	}
	return a.codes.Verify(acct.TOTPSecret, code)
}

// Disable removes the stored secret. The product must have re-proved the
// password (and a code) first. epoch is as in [Authenticator.ConfirmEnrolment].
func (a *Authenticator) Disable(epoch uint64) error {
	return a.store.Update(func(acct *credstore.Account) error {
		if err := acct.InSession(epoch); err != nil {
			return err
		}
		acct.TOTPSecret = ""
		return nil
	})
}
