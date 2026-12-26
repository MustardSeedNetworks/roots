// SPDX-License-Identifier: BUSL-1.1

package passwordchange_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/credstore"
	"github.com/MustardSeedNetworks/roots/pkg/csrf"
	"github.com/MustardSeedNetworks/roots/pkg/lockout"
	"github.com/MustardSeedNetworks/roots/pkg/password"
	"github.com/MustardSeedNetworks/roots/pkg/passwordchange"
	"github.com/MustardSeedNetworks/roots/pkg/passwordpolicy"
	"github.com/MustardSeedNetworks/roots/pkg/session"
)

const (
	username    = "admin"
	client      = "192.0.2.1"
	oldPassword = "violet harbor lantern quiet river"
	newPassword = "copper meadow thistle anchor drift"
	maxFailures = 2
)

func TestMain(m *testing.M) {
	password.UseTestCost()
	os.Exit(m.Run())
}

type fixture struct {
	// epochDown makes the session manager's epoch source fail.
	epochDown atomic.Bool
	store     *credstore.Store
	sessions  *session.Manager
	changer   *passwordchange.Changer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	trust, err := credstore.ProcessTrust()
	if err != nil {
		t.Fatalf("ProcessTrust: %v", err)
	}
	store, err := credstore.Open(filepath.Join(t.TempDir(), "credentials"), credstore.Options{Trust: trust})
	if err != nil {
		t.Fatalf("credstore.Open: %v", err)
	}
	hash, err := password.Hash(oldPassword)
	if err != nil {
		t.Fatalf("password.Hash: %v", err)
	}
	if err := store.Claim(username, hash); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	guard, err := lockout.New(lockout.Config{
		MaxFailures:           maxFailures,
		LockDuration:          15 * time.Minute,
		MaxVerifiesPerClient:  4,
		MaxConcurrentVerifies: 4,
		VerifyWait:            time.Second,
	})
	if err != nil {
		t.Fatalf("lockout.New: %v", err)
	}
	key, err := session.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{}
	tokens := csrf.NewManager()
	t.Cleanup(tokens.Stop)
	sessions, err := session.New(session.Config{
		Key:          key,
		Issuer:       "test",
		CookiePrefix: "test",
		Lifetime:     time.Hour,
		Epoch: func(_ context.Context, account string) (uint64, error) {
			acct, err := store.Account()
			switch {
			case f.epochDown.Load():
				return 0, errors.New("the account cannot be read")
			case err != nil:
				return 0, err
			case acct.Username != account:
				return 0, nil
			}
			return acct.Epoch, nil
		},
		CSRF: tokens,
	})
	if err != nil {
		t.Fatalf("session.New: %v", err)
	}
	f.store, f.sessions = store, sessions
	f.changer = &passwordchange.Changer{Guard: guard, Store: store, Sessions: sessions}
	return f
}

// signIn opens a browser session and returns its access token and claims.
func (f *fixture) signIn(t *testing.T) (string, session.Claims) {
	t.Helper()
	tok, err := f.sessions.Start(username)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return tok.Access, f.claims(t, tok.Access)
}

func (f *fixture) claims(t *testing.T, access string) session.Claims {
	t.Helper()
	c, err := f.sessions.Authenticate(access)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	return c
}

func (f *fixture) account(t *testing.T) credstore.Account {
	t.Helper()
	acct, err := f.store.Account()
	if err != nil {
		t.Fatalf("Account: %v", err)
	}
	return acct
}

// breachHook runs a function while the policy check consults it.
type breachHook func()

func (h breachHook) Count(context.Context, string) (int, error) {
	h()
	return 0, nil
}

func TestChange_Refusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		claims  func(session.Claims) session.Claims
		current string
		next    string
		want    error
		policy  error
	}{
		{
			name:    "local credential",
			claims:  func(c session.Claims) session.Claims { c.Kind = session.KindLocal; return c },
			current: oldPassword,
			next:    newPassword,
			want:    passwordchange.ErrBrowserOnly,
		},
		{
			name:    "wrong current password",
			current: "not the password at all",
			next:    newPassword,
			want:    passwordchange.ErrWrongPassword,
		},
		{
			name:    "session of another account",
			claims:  func(c session.Claims) session.Claims { c.Username = "someone-else"; return c },
			current: oldPassword,
			next:    newPassword,
			want:    passwordchange.ErrWrongPassword,
		},
		{
			name:    "too short",
			current: oldPassword,
			next:    "short",
			want:    passwordchange.ErrPolicy,
			policy:  passwordpolicy.ErrTooShort,
		},
		{
			name:    "built from the username",
			current: oldPassword,
			next:    "adminadminadmin",
			want:    passwordchange.ErrPolicy,
			policy:  passwordpolicy.ErrTooWeak,
		},
		{
			name:    "same as the current password",
			current: oldPassword,
			next:    oldPassword,
			want:    passwordchange.ErrPolicy,
			policy:  passwordchange.ErrSamePassword,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			access, c := f.signIn(t)
			if tt.claims != nil {
				c = tt.claims(c)
			}
			before := f.account(t)

			_, err := f.changer.Change(t.Context(), client, c, tt.current, tt.next)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Change error = %v, want %v", err, tt.want)
			}
			if tt.policy != nil && !errors.Is(err, tt.policy) {
				t.Fatalf("Change error = %v, want it to wrap %v", err, tt.policy)
			}
			if tt.policy != nil && !errors.Is(tt.policy, passwordchange.ErrSamePassword) {
				var rejection *passwordpolicy.Rejection
				if !errors.As(err, &rejection) {
					t.Fatalf("Change error = %v, want a *passwordpolicy.Rejection", err)
				}
			}
			after := f.account(t)
			if after.PasswordHash != before.PasswordHash || after.Epoch != before.Epoch {
				t.Fatal("a refused change wrote the account")
			}
			if _, err := f.sessions.Authenticate(access); err != nil {
				t.Fatalf("a refused change ended the session: %v", err)
			}
		})
	}
}

func TestChange_WrongPasswordFeedsTheLock(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, c := f.signIn(t)
	for range maxFailures {
		if _, err := f.changer.Change(t.Context(), client, c, "not the password at all", newPassword); !errors.Is(err, passwordchange.ErrWrongPassword) {
			t.Fatalf("Change error = %v, want ErrWrongPassword", err)
		}
	}
	// Locked now: even the right password is refused.
	if _, err := f.changer.Change(t.Context(), client, c, oldPassword, newPassword); !errors.Is(err, passwordchange.ErrLocked) {
		t.Fatalf("Change error = %v, want ErrLocked", err)
	}
}

func TestChange_EndsOtherSessionsAndKeepsTheCaller(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	other, _ := f.signIn(t)
	callerAccess, caller := f.signIn(t)
	before := f.account(t)

	tok, err := f.changer.Change(t.Context(), client, caller, oldPassword, newPassword)
	if err != nil {
		t.Fatalf("Change: %v", err)
	}

	after := f.account(t)
	if after.Epoch <= before.Epoch {
		t.Fatalf("epoch = %d, want it past %d", after.Epoch, before.Epoch)
	}
	if ok, err := password.Verify(after.PasswordHash, newPassword); err != nil || !ok {
		t.Fatalf("new password does not verify: %v, %v", ok, err)
	}
	for name, access := range map[string]string{"other session": other, "caller's old token": callerAccess} {
		if _, err := f.sessions.Authenticate(access); !errors.Is(err, session.ErrInvalidToken) {
			t.Fatalf("%s: Authenticate error = %v, want ErrInvalidToken", name, err)
		}
	}
	got := f.claims(t, tok.Access)
	if got.Username != username || got.Kind != session.KindBrowser || got.Epoch != after.Epoch {
		t.Fatalf("new session claims = %+v, want %s on epoch %d", got, username, after.Epoch)
	}
	if _, err := f.sessions.Refresh(tok.Refresh); err != nil {
		t.Fatalf("new session's refresh token refused: %v", err)
	}
}

func TestChange_ConcurrentChangeLoses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	access, c := f.signIn(t)
	var raced string
	f.changer.Breach = breachHook(func() {
		// Another request replaces the password while this one is checking
		// the policy; the store moves the epoch for it.
		hash, err := password.Hash("a third password nobody guesses")
		if err != nil {
			t.Error(err)
			return
		}
		raced = hash
		if err := f.store.Update(func(a *credstore.Account) error { a.PasswordHash = hash; return nil }); err != nil {
			t.Error(err)
		}
	})
	before := f.account(t)

	if _, err := f.changer.Change(t.Context(), client, c, oldPassword, newPassword); !errors.Is(err, passwordchange.ErrConcurrent) {
		t.Fatalf("Change error = %v, want ErrConcurrent", err)
	}
	after := f.account(t)
	if after.PasswordHash != raced || after.Epoch != before.Epoch+1 {
		t.Fatal("the losing change wrote the account")
	}
	// The epoch moved for the other change, so the old token fails on it; the
	// losing change opened no session of its own.
	if _, err := f.sessions.Authenticate(access); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("Authenticate error = %v, want ErrInvalidToken", err)
	}
}

func TestChange_NoNewSessionStillChangesThePassword(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	access, c := f.signIn(t)
	before := f.account(t)
	f.epochDown.Store(true)

	_, err := f.changer.Change(t.Context(), client, c, oldPassword, newPassword)
	if !errors.Is(err, passwordchange.ErrSignInAgain) || !errors.Is(err, session.ErrUnavailable) {
		t.Fatalf("Change error = %v, want ErrSignInAgain wrapping ErrUnavailable", err)
	}
	f.epochDown.Store(false)
	after := f.account(t)
	if after.Epoch <= before.Epoch {
		t.Fatal("the password change was not written")
	}
	if _, err := f.sessions.Authenticate(access); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("Authenticate error = %v, want ErrInvalidToken", err)
	}
}
