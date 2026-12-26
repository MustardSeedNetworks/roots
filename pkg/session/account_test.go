// SPDX-License-Identifier: BUSL-1.1

package session_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/csrf"
	"github.com/MustardSeedNetworks/roots/pkg/session"
)

// held is everything one account holds at once.
type held struct {
	browser session.Tokens
	local   session.Local
	pending session.Pending
	csrfKey string
	csrfTok string
}

func (f *fixture) hold(t *testing.T, account string) held {
	t.Helper()
	var h held
	var err error
	if h.browser, err = f.m.Start(account); err != nil {
		t.Fatalf("Start(%q): %v", account, err)
	}
	if h.local, err = f.m.IssueLocal(account); err != nil {
		t.Fatalf("IssueLocal(%q): %v", account, err)
	}
	if h.pending, err = f.m.BeginSecondFactor(account); err != nil {
		t.Fatalf("BeginSecondFactor(%q): %v", account, err)
	}
	h.csrfKey = csrf.SessionKey(h.browser.Access)
	if h.csrfTok, err = f.csrf.Generate(h.csrfKey); err != nil {
		t.Fatal(err)
	}
	return h
}

// live reports, credential by credential, what of h still works. The refresh
// token is checked last because redeeming it rotates the access token.
func (f *fixture) live(h held) map[string]bool {
	_, pendingErr := f.m.PendingUser(h.pending.Token)
	got := map[string]bool{
		"browser": f.valid(h.browser.Access),
		"local":   f.valid(h.local.Token),
		"pending": pendingErr == nil,
		"csrf":    f.csrf.Validate(h.csrfKey, h.csrfTok) == nil,
	}
	_, refreshErr := f.m.Refresh(h.browser.Refresh)
	got["refresh"] = refreshErr == nil
	return got
}

// TestAccounts_OneAccountsChangeLeavesTheOtherAlone: every way an account's
// credentials end ends that account's and nobody else's.
func TestAccounts_OneAccountsChangeLeavesTheOtherAlone(t *testing.T) {
	t.Parallel()
	all := map[string]bool{"browser": true, "local": true, "pending": true, "csrf": true, "refresh": true}
	// An epoch change ends sessions when next presented, so the CSRF entry of
	// the ended access token stays until the session is swept; RevokeAccount
	// ends it at once.
	lazy := map[string]bool{"browser": false, "local": false, "pending": false, "csrf": true, "refresh": false}
	none := map[string]bool{"browser": false, "local": false, "pending": false, "csrf": false, "refresh": false}
	tests := []struct {
		name   string
		change func(f *fixture)
		bob    map[string]bool
	}{
		{"password changed", func(f *fixture) { f.setEpoch("bob", 2) }, lazy},
		{"account removed", func(f *fixture) { f.setEpoch("bob", 0) }, lazy},
		{"revoked", func(f *fixture) { f.m.RevokeAccount("bob") }, none},
		{"revoked and password changed", func(f *fixture) {
			f.setEpoch("bob", 2)
			f.m.RevokeAccount("bob")
		}, none},
		{"another account revoked", func(f *fixture) { f.m.RevokeAccount("carol") }, all},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.setEpoch("alice", 1)
			f.setEpoch("bob", 1)
			alice, bob := f.hold(t, "alice"), f.hold(t, "bob")

			tt.change(f)

			if got := f.live(bob); fmt.Sprint(got) != fmt.Sprint(tt.bob) {
				t.Errorf("bob: %v, want %v", got, tt.bob)
			}
			if got := f.live(alice); fmt.Sprint(got) != fmt.Sprint(all) {
				t.Errorf("alice: %v, want all live", got)
			}
		})
	}
}

func TestAccounts_UnknownAccountGetsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.m.Start("mallory"); !errors.Is(err, session.ErrNoEpoch) {
		t.Errorf("Start = %v, want ErrNoEpoch", err)
	}
	if _, err := f.m.IssueLocal("mallory"); !errors.Is(err, session.ErrNoEpoch) {
		t.Errorf("IssueLocal = %v, want ErrNoEpoch", err)
	}
	if _, err := f.m.BeginSecondFactor("mallory"); !errors.Is(err, session.ErrNoEpoch) {
		t.Errorf("BeginSecondFactor = %v, want ErrNoEpoch", err)
	}
}

// TestAccounts_EpochIsReadForTheTokensAccount: a session is checked against
// its own account's epoch, never another's.
func TestAccounts_EpochIsReadForTheTokensAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setEpoch("alice", 7)
	f.setEpoch("bob", 1)
	tok, err := f.m.Start("alice")
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.m.Authenticate(tok.Access)
	if err != nil || c.Username != "alice" || c.Epoch != 7 {
		t.Fatalf("Authenticate = %+v, %v", c, err)
	}
	// bob moving to alice's epoch, or alice's moving to bob's, must not matter
	// to anyone but alice.
	f.setEpoch("bob", 7)
	if !f.valid(tok.Access) {
		t.Fatal("another account's epoch ended alice's session")
	}
	f.setEpoch("alice", 1)
	if f.valid(tok.Access) {
		t.Fatal("alice's epoch moved and her session survived")
	}
}

// TestAccounts_CapsArePerAccount: an account past its own bound drops its own
// oldest, never another account's.
func TestAccounts_CapsArePerAccount(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cap  int
		// issue opens one for account and returns a check that it still works.
		issue func(t *testing.T, f *fixture, account string) func() bool
	}{
		{"browser", session.MaxAccountSessions, func(t *testing.T, f *fixture, account string) func() bool {
			t.Helper()
			tok, err := f.m.Start(account)
			if err != nil {
				t.Fatal(err)
			}
			return func() bool { return f.valid(tok.Access) }
		}},
		{"local", session.MaxLocal, func(t *testing.T, f *fixture, account string) func() bool {
			t.Helper()
			l, err := f.m.IssueLocal(account)
			if err != nil {
				t.Fatal(err)
			}
			return func() bool { return f.valid(l.Token) }
		}},
		{"pending", session.MaxAccountPending, func(t *testing.T, f *fixture, account string) func() bool {
			t.Helper()
			p, err := f.m.BeginSecondFactor(account)
			if err != nil {
				t.Fatal(err)
			}
			return func() bool {
				_, err := f.m.PendingUser(p.Token)
				return err == nil
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.setEpoch("alice", 1)
			f.setEpoch("bob", 1)
			alice := tt.issue(t, f, "alice")
			f.clock.Advance(time.Second)
			bobOldest := tt.issue(t, f, "bob")
			for range 3 * tt.cap {
				f.clock.Advance(time.Second)
				tt.issue(t, f, "bob")
			}
			if !alice() {
				t.Error("bob's issues evicted alice's")
			}
			if bobOldest() {
				t.Error("bob passed his own bound")
			}
		})
	}
}

// TestAccounts_TotalCapDropsTheOldestOfAnyAccount: memory stays bounded when
// many accounts each stay inside their own bound.
func TestAccounts_TotalCapDropsTheOldestOfAnyAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	accounts := session.MaxSessions / session.MaxAccountSessions
	var oldest, second session.Tokens
	for i := range accounts {
		name := fmt.Sprintf("user-%d", i)
		f.setEpoch(name, 1)
		for j := range session.MaxAccountSessions {
			tok, err := f.m.Start(name)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case i == 0 && j == 0:
				oldest = tok
			case i == 0 && j == 1:
				second = tok
			}
			f.clock.Advance(time.Millisecond)
		}
	}
	if !f.valid(oldest.Access) {
		t.Fatal("dropped before the total cap")
	}
	f.setEpoch("newcomer", 1)
	if _, err := f.m.Start("newcomer"); err != nil {
		t.Fatal(err)
	}
	if f.valid(oldest.Access) {
		t.Error("the oldest session survived the total cap")
	}
	if !f.valid(second.Access) {
		t.Error("the total cap dropped more than the oldest")
	}
}

// TestAccounts_EpochIsReadOutsideTheLock: a product's epoch source may be a
// database read, so the manager never holds its lock across it. An epoch
// source that takes the lock itself would deadlock here otherwise.
func TestAccounts_EpochIsReadOutsideTheLock(t *testing.T) {
	t.Parallel()
	key, err := session.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	c := csrf.NewManager()
	t.Cleanup(c.Stop)
	var m *session.Manager
	m, err = session.New(session.Config{
		Key: key, Issuer: issuer, CookiePrefix: prefix, Lifetime: lifetime, CSRF: c,
		Epoch: func(context.Context, string) (uint64, error) {
			_ = m.PendingEntries()
			return 1, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		tok, err := m.Start("alice")
		if err == nil {
			_, err = m.Authenticate(tok.Access)
		}
		if err == nil {
			_, err = m.Refresh(tok.Refresh)
		}
		if err == nil {
			_, err = m.IssueLocal("alice")
		}
		if err == nil {
			var p session.Pending
			if p, err = m.BeginSecondFactor("alice"); err == nil {
				if _, err = m.PendingUser(p.Token); err == nil {
					_, err = m.FinishSecondFactor(p.Token, accept)
				}
			}
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the epoch source was called with the manager's lock held")
	}
}
