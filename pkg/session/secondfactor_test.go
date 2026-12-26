// SPDX-License-Identifier: BUSL-1.1

package session_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/session"
)

func (f *fixture) begin(t *testing.T) session.Pending {
	t.Helper()
	p, err := f.m.BeginSecondFactor("admin")
	if err != nil {
		t.Fatalf("BeginSecondFactor: %v", err)
	}
	return p
}

var errWrongCode = errors.New("wrong code")

// pass is a verify that accepts the factor of the account it is given and
// records which account that was.
func pass(got *string) func(string) error {
	return func(username string) error {
		*got = username
		return nil
	}
}

func accept(string) error { return nil }

func TestSecondFactor_FinishOpensOneSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.begin(t)
	if want := f.clock.Now().Add(session.PendingTTL); !p.Expires.Equal(want) {
		t.Errorf("Expires = %v, want %v", p.Expires, want)
	}
	if user, err := f.m.PendingUser(p.Token); err != nil || user != "admin" {
		t.Fatalf("PendingUser = %q, %v", user, err)
	}
	var verified string
	tok, err := f.m.FinishSecondFactor(p.Token, pass(&verified))
	if err != nil {
		t.Fatalf("FinishSecondFactor: %v", err)
	}
	if verified != "admin" {
		t.Errorf("verify was asked about %q, want the account the token was minted for", verified)
	}
	c, err := f.m.Authenticate(tok.Access)
	if err != nil || c.Username != "admin" || c.Kind != session.KindBrowser {
		t.Fatalf("Authenticate = %+v, %v", c, err)
	}
	if _, err := f.m.Refresh(tok.Refresh); err != nil {
		t.Fatalf("the finished session cannot refresh: %v", err)
	}
	if f.m.PendingEntries() != 0 {
		t.Error("pending state survived the finish")
	}
}

// A pending token proves only the password stage. Every path that grants or
// names a session refuses it.
func TestSecondFactor_PendingTokenIsNotASessionCredential(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	other := f.start(t)
	p := f.begin(t)

	if _, err := f.m.Authenticate(p.Token); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("Authenticate accepted a pending token: %v", err)
	}
	if _, err := f.m.Refresh(p.Token); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("Refresh accepted a pending token: %v", err)
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/logout", nil)
	r.Header.Set("Authorization", "Bearer "+p.Token)
	r.AddCookie(browserCookie("_refresh", p.Token))
	if got := f.m.Logout(httptest.NewRecorder(), r); got != "" {
		t.Errorf("Logout named a session from a pending token: %q", got)
	}
	// None of that spent or disturbed anything.
	if !f.valid(other.Access) {
		t.Error("another session was disturbed")
	}
	if _, err := f.m.FinishSecondFactor(p.Token, accept); err != nil {
		t.Errorf("pending token lost by the refused uses: %v", err)
	}

	// The reverse: session credentials are not pending tokens.
	for name, tok := range map[string]string{"access": other.Access, "refresh": other.Refresh} {
		if _, err := f.m.PendingUser(tok); !errors.Is(err, session.ErrInvalidToken) {
			t.Errorf("PendingUser accepted a %s token: %v", name, err)
		}
		if _, err := f.m.FinishSecondFactor(tok, accept); !errors.Is(err, session.ErrInvalidToken) {
			t.Errorf("FinishSecondFactor accepted a %s token: %v", name, err)
		}
	}
	local, err := f.m.IssueLocal("admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.FinishSecondFactor(local.Token, accept); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("FinishSecondFactor accepted a local credential: %v", err)
	}
}

func TestSecondFactor_Refusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// misuse runs between begin and finish.
		misuse func(f *fixture, p session.Pending)
	}{
		{"replayed after a finish", func(f *fixture, p session.Pending) {
			if _, err := f.m.FinishSecondFactor(p.Token, accept); err != nil {
				panic(err)
			}
		}},
		{"spent by a wrong code", func(f *fixture, p session.Pending) {
			if _, err := f.m.FinishSecondFactor(p.Token, func(string) error { return errWrongCode }); !errors.Is(err, errWrongCode) {
				panic(err)
			}
		}},
		{"expired", func(f *fixture, _ session.Pending) { f.clock.Advance(session.PendingTTL) }},
		{"account epoch moved on", func(f *fixture, _ session.Pending) { f.epoch.Add(1) }},
		{"account gone", func(f *fixture, _ session.Pending) { f.epoch.Store(0) }},
		{"revoked with every session", func(f *fixture, _ session.Pending) { f.m.RevokeAll() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			p := f.begin(t)
			tt.misuse(f, p)
			before := f.m.PendingEntries()
			called := false
			if _, err := f.m.FinishSecondFactor(p.Token, func(string) error {
				called = true
				return nil
			}); !errors.Is(err, session.ErrInvalidToken) {
				t.Fatalf("FinishSecondFactor = %v, want ErrInvalidToken", err)
			}
			if called {
				t.Error("verify ran for a refused token")
			}
			if _, err := f.m.PendingUser(p.Token); !errors.Is(err, session.ErrInvalidToken) {
				t.Errorf("token still live after a refused finish: %v", err)
			}
			if f.m.PendingEntries() > before {
				t.Error("a refusal added pending state")
			}
			// A refused finish is spent: it cannot be retried once the
			// account is back to its minted epoch.
			f.epoch.Store(1)
			if _, err := f.m.FinishSecondFactor(p.Token, accept); !errors.Is(err, session.ErrInvalidToken) {
				t.Errorf("a refused token was redeemable afterwards: %v", err)
			}
		})
	}
}

// The epoch is checked again after verify, which runs outside the lock: a
// recovery that lands while the code is being checked ends the login.
func TestSecondFactor_EpochMovedDuringVerify(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.begin(t)
	if _, err := f.m.FinishSecondFactor(p.Token, func(string) error {
		f.epoch.Add(1)
		return nil
	}); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("FinishSecondFactor = %v, want ErrInvalidToken", err)
	}
}

func TestSecondFactor_PendingUserDoesNotSpendAndRefusesWhatFinishRefuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.begin(t)
	for range 3 {
		if _, err := f.m.PendingUser(p.Token); err != nil {
			t.Fatalf("PendingUser spent the token: %v", err)
		}
	}
	f.clock.Advance(session.PendingTTL - time.Nanosecond)
	if _, err := f.m.PendingUser(p.Token); err != nil {
		t.Fatalf("refused before expiry: %v", err)
	}
	f.clock.Advance(time.Nanosecond)
	if _, err := f.m.PendingUser(p.Token); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("accepted at expiry: %v", err)
	}

	q := f.begin(t)
	f.epoch.Add(1)
	if _, err := f.m.PendingUser(q.Token); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("accepted across an epoch change: %v", err)
	}
	if _, err := f.m.PendingUser(""); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("accepted an empty token: %v", err)
	}
}

func TestSecondFactor_BeginFailsClosedWithoutEpoch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.epoch.Store(0)
	if _, err := f.m.BeginSecondFactor("admin"); !errors.Is(err, session.ErrNoEpoch) {
		t.Fatalf("BeginSecondFactor = %v, want ErrNoEpoch", err)
	}
	if f.m.PendingEntries() != 0 {
		t.Fatal("pending state recorded without an epoch")
	}
}

// Concurrent requests on one token get one guess between them: the token is
// claimed before verify runs, so a stolen or replayed pending token cannot be
// used to try several codes at once.
func TestSecondFactor_ConcurrentFinishGetsOneGuess(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		verify error
	}{
		{"wrong codes", errWrongCode},
		{"right codes", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			p := f.begin(t)
			var calls, wins atomic.Int32
			start := make(chan struct{})
			var wg sync.WaitGroup
			for range 32 {
				wg.Go(func() {
					<-start
					_, err := f.m.FinishSecondFactor(p.Token, func(string) error {
						calls.Add(1)
						return tt.verify
					})
					if err == nil {
						wins.Add(1)
					}
				})
			}
			close(start)
			wg.Wait()
			if got := calls.Load(); got != 1 {
				t.Fatalf("verify ran %d times, want exactly 1", got)
			}
			wantWins := int32(0)
			if tt.verify == nil {
				wantWins = 1
			}
			if got := wins.Load(); got != wantWins {
				t.Fatalf("%d sessions opened, want %d", got, wantWins)
			}
			if f.m.PendingEntries() != 0 {
				t.Fatal("the token survived its one guess")
			}
		})
	}
}

func TestSecondFactor_PendingIsBoundedAndSwept(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	browser := f.start(t)
	oldest := f.begin(t)
	f.clock.Advance(time.Second)
	for range session.MaxAccountPending - 1 {
		f.begin(t)
		f.clock.Advance(time.Millisecond)
	}
	if _, err := f.m.PendingUser(oldest.Token); err != nil {
		t.Fatalf("dropped before the cap: %v", err)
	}
	newest := f.begin(t)
	if f.m.PendingEntries() != session.MaxAccountPending {
		t.Fatalf("PendingEntries = %d, want %d", f.m.PendingEntries(), session.MaxAccountPending)
	}
	if _, err := f.m.PendingUser(oldest.Token); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("the oldest pending token survived the cap")
	}
	if _, err := f.m.PendingUser(newest.Token); err != nil {
		t.Fatalf("the newest was dropped: %v", err)
	}
	if !f.valid(browser.Access) {
		t.Fatal("pending tokens evicted a browser session")
	}

	f.clock.Advance(session.PendingTTL)
	f.begin(t)
	if got := f.m.PendingEntries(); got != 1 {
		t.Fatalf("expired pending state not swept: %d entries", got)
	}
}

// Each pending token speaks for the account it was minted for, and only that
// one: verify and the session both get the minted name, whichever token
// finishes first.
func TestSecondFactor_TokensAreBoundToTheirAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setEpoch("alice", 1)
	f.setEpoch("bob", 1)
	alice, err := f.m.BeginSecondFactor("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := f.m.BeginSecondFactor("bob")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		token string
		want  string
	}{{bob.Token, "bob"}, {alice.Token, "alice"}} {
		if user, err := f.m.PendingUser(tc.token); err != nil || user != tc.want {
			t.Fatalf("PendingUser = %q, %v; want %q", user, err, tc.want)
		}
		var verified string
		tok, err := f.m.FinishSecondFactor(tc.token, pass(&verified))
		if err != nil {
			t.Fatal(err)
		}
		if verified != tc.want {
			t.Errorf("verify was asked about %q, want %q", verified, tc.want)
		}
		c, err := f.m.Authenticate(tok.Access)
		if err != nil || c.Username != tc.want {
			t.Errorf("session speaks for %q (%v), want %q", c.Username, err, tc.want)
		}
	}
}
