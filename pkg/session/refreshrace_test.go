// SPDX-License-Identifier: BUSL-1.1

package session_test

import (
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/session"
)

// browser is the cookies every tab shares.
type browser map[string]string

func (b browser) keep(answer *httptest.ResponseRecorder) {
	for _, c := range answer.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(b, c.Name)
		} else {
			b[c.Name] = c.Value
		}
	}
}

// refresh sends what the browser holds now. The caller decides when the answer
// arrives, by when it calls keep.
func (b browser) refresh(t *testing.T, m *session.Manager) (*httptest.ResponseRecorder, error) {
	t.Helper()
	tok := session.Tokens{Access: b[prefix+"_access"], Refresh: b[prefix+"_refresh"]}
	r := request(t, tok, tok.Access != "", tok.Refresh != "")
	w := httptest.NewRecorder()
	_, err := m.RefreshCookies(w, r)
	return w, err
}

func signedIn(t *testing.T, f *fixture) browser {
	t.Helper()
	w := httptest.NewRecorder()
	f.m.SetCookies(w, f.start(t))
	b := browser{}
	b.keep(w)
	return b
}

func (b browser) access() string { return b[prefix+"_access"] }

func TestRefreshCookies_TwoTabsAtOnceKeepTheSession(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		winnerFirst bool
	}{
		{name: "the winner's answer arrives first", winnerFirst: true},
		{name: "the winner is slow, and the loser hears first"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			b := signedIn(t, f)
			winner, err := b.refresh(t, f.m)
			if err != nil {
				t.Fatalf("winner: %v", err)
			}
			loser, err := b.refresh(t, f.m)
			if !errors.Is(err, session.ErrRotated) {
				t.Fatalf("loser: got %v, want ErrRotated", err)
			}
			if len(loser.Result().Cookies()) != 0 {
				t.Error("the loser's answer touched the shared cookies")
			}

			if tt.winnerFirst {
				b.keep(winner)
				b.keep(loser)
			} else {
				b.keep(loser)
				// The loser tries again before the winner's answer lands.
				again, againErr := b.refresh(t, f.m)
				if !errors.Is(againErr, session.ErrRotated) {
					t.Fatalf("loser again: got %v, want ErrRotated", againErr)
				}
				b.keep(again)
				b.keep(winner)
			}
			if !f.valid(b.access()) {
				t.Fatal("the browser lost its session")
			}
			next, err := b.refresh(t, f.m)
			if err != nil {
				t.Fatalf("the winner's refresh token is spent: %v", err)
			}
			b.keep(next)
			if !f.valid(b.access()) {
				t.Fatal("the session did not survive the next refresh")
			}
		})
	}
}

// The daemon renews the session, and the operator signs out before the answer
// is back. The pair in it must be dead when the browser stores it.
func TestLogout_EndsASessionWhoseRenewalIsOnItsWay(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name            string
		access, refresh bool
		expireAccess    bool
	}{
		{name: "both cookies", access: true, refresh: true},
		{name: "access cookie only", access: true},
		{name: "expired access cookie", access: true, expireAccess: true},
		{name: "refresh cookie only", refresh: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			old := f.start(t)
			if tt.expireAccess {
				f.clock.Advance(session.AccessTTL + time.Minute)
			}
			late := httptest.NewRecorder()
			if _, err := f.m.RefreshCookies(late, request(t, old, false, true)); err != nil {
				t.Fatal(err)
			}
			if user := f.m.Logout(httptest.NewRecorder(), request(t, old, tt.access, tt.refresh)); user != "admin" {
				t.Errorf("Logout returned %q, want admin", user)
			}

			b := browser{}
			b.keep(late)
			if b.access() == "" {
				t.Fatal("the renewal set no access cookie")
			}
			if f.valid(b.access()) {
				t.Error("the renewed access token is still live")
			}
			if _, err := b.refresh(t, f.m); !errors.Is(err, session.ErrInvalidToken) {
				t.Errorf("the renewed refresh token: got %v, want ErrInvalidToken", err)
			}
		})
	}
}

// The answer can arrive after another tab, a sign-in or a password change gave
// the browser a new pair, and clearing would delete that one.
func TestRefreshCookies_ARefusalLeavesTheCookiesAlone(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// kill makes the browser's refresh token dead, and returns the manager
		// that is running afterwards.
		kill func(t *testing.T, f *fixture, b browser) *session.Manager
	}{
		{name: "unknown token", kill: func(_ *testing.T, f *fixture, b browser) *session.Manager {
			b[prefix+"_refresh"] = "never-issued"
			return f.m
		}},
		{name: "signed out", kill: func(_ *testing.T, f *fixture, _ browser) *session.Manager {
			f.m.RevokeAll()
			return f.m
		}},
		{name: "past the session's end", kill: func(_ *testing.T, f *fixture, _ browser) *session.Manager {
			f.clock.Advance(lifetime)
			return f.m
		}},
		{name: "just rotated, but the password changed since", kill: func(t *testing.T, f *fixture, b browser) *session.Manager {
			if _, err := b.refresh(t, f.m); err != nil {
				t.Fatal(err)
			}
			f.epoch.Add(1)
			return f.m
		}},
		{name: "just rotated, but the daemon restarted since", kill: func(t *testing.T, f *fixture, b browser) *session.Manager {
			if _, err := b.refresh(t, f.m); err != nil {
				t.Fatal(err)
			}
			return newFixture(t).m
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			b := signedIn(t, f)
			m := tt.kill(t, f, b)
			answer, err := b.refresh(t, m)
			if !errors.Is(err, session.ErrInvalidToken) || errors.Is(err, session.ErrRotated) {
				t.Fatalf("got %v, want a plain ErrInvalidToken", err)
			}
			if len(answer.Result().Cookies()) != 0 {
				t.Error("the refusal touched the shared cookies")
			}
			if m.Renewable(request(t, session.Tokens{Refresh: b[prefix+"_refresh"]}, false, true)) {
				t.Error("a dead cookie counts as a session worth renewing")
			}
		})
	}
}

func TestRefreshCookies_WithoutARefreshCookie(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	answer, err := browser{}.refresh(t, f.m)
	if !errors.Is(err, session.ErrNoToken) {
		t.Fatalf("got %v, want ErrNoToken", err)
	}
	// Another tab may be signing in at this moment.
	if len(answer.Result().Cookies()) != 0 {
		t.Error("cleared cookies for a request that presented none")
	}
}

func TestRefresh_StolenTokenReplayed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.start(t)
	second, err := f.m.Refresh(first.Refresh)
	if err != nil {
		t.Fatal(err)
	}

	// Asking all through the window never redeems the token, holds on to
	// nothing more, and does not move the window's end.
	held := f.m.RefreshEntries()
	for range int(session.ReuseGrace / time.Second) {
		f.clock.Advance(time.Second)
		tok, replayErr := f.m.Refresh(first.Refresh)
		if !errors.Is(replayErr, session.ErrRotated) || tok != (session.Tokens{}) {
			t.Fatalf("replay inside the window: got %v and tokens %t", replayErr, tok != (session.Tokens{}))
		}
	}
	if got := f.m.RefreshEntries(); got != held {
		t.Errorf("replays grew the refresh index from %d to %d", held, got)
	}
	if !f.valid(second.Access) {
		t.Fatal("replays inside the window ended the session")
	}

	f.clock.Advance(time.Second)
	if _, err = f.m.Refresh(first.Refresh); !errors.Is(err, session.ErrInvalidToken) || errors.Is(err, session.ErrRotated) {
		t.Fatalf("replay after the window: got %v, want a plain ErrInvalidToken", err)
	}
	if f.valid(second.Access) {
		t.Error("the session survived a stolen token")
	}
	if _, err = f.m.Refresh(second.Refresh); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("the newest refresh token survived a stolen one: %v", err)
	}
}

func TestRefresh_LosingTheRaceDoesNotExtendTheSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.start(t)
	f.clock.Advance(lifetime - 2*time.Second)
	second, err := f.m.Refresh(first.Refresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.m.Refresh(first.Refresh); !errors.Is(err, session.ErrRotated) {
		t.Fatalf("got %v, want ErrRotated", err)
	}
	// Still inside the race window, but past the end the login set.
	f.clock.Advance(2 * time.Second)
	if _, err = f.m.Refresh(first.Refresh); errors.Is(err, session.ErrRotated) {
		t.Error("a session past its end still answers as live")
	}
	if f.valid(second.Access) {
		t.Error("the session outlived the end its login set")
	}
}

func TestRenewable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.start(t)
	if f.m.Renewable(request(t, first, true, false)) {
		t.Error("a request without a refresh cookie counts as renewable")
	}
	for range 3 {
		if !f.m.Renewable(request(t, first, false, true)) {
			t.Fatal("a live session's cookie is not renewable")
		}
	}
	second, err := f.m.Refresh(first.Refresh)
	if err != nil {
		t.Fatalf("asking spent the token: %v", err)
	}
	// Refresh has to see a token that turns up again, to end the session.
	f.clock.Advance(time.Hour)
	if !f.m.Renewable(request(t, first, false, true)) || !f.m.Renewable(request(t, second, false, true)) {
		t.Error("a live session's current and previous token are not both renewable")
	}
	// Only the caller's clock moved: asking must not have extended the session.
	f.clock.Advance(lifetime - time.Hour)
	if f.m.Renewable(request(t, second, false, true)) {
		t.Error("a session past its end is renewable")
	}
}
