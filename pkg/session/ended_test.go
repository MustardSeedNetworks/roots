// SPDX-License-Identifier: BUSL-1.1

package session_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/session"
)

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (f *fixture) liveID(t *testing.T, id string) bool {
	t.Helper()
	live, err := f.m.Live(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return live
}

// TestEnded_ClosesHoweverTheSessionEnds: and by the time it is closed, the
// session no longer authenticates.
func TestEnded_ClosesHoweverTheSessionEnds(t *testing.T) {
	t.Parallel()
	ways := map[string]func(t *testing.T, f *fixture, tok session.Tokens, id string){
		"logout": func(t *testing.T, f *fixture, tok session.Tokens, _ string) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			r.AddCookie(browserCookie("_access", tok.Access))
			f.m.Logout(httptest.NewRecorder(), r)
		},
		"revoked":         func(_ *testing.T, f *fixture, _ session.Tokens, id string) { f.m.Revoke(id) },
		"account revoked": func(_ *testing.T, f *fixture, _ session.Tokens, _ string) { f.m.RevokeAccount("admin") },
		"all revoked":     func(_ *testing.T, f *fixture, _ session.Tokens, _ string) { f.m.RevokeAll() },
		"refresh token reused": func(t *testing.T, f *fixture, tok session.Tokens, _ string) {
			if _, err := f.m.Refresh(tok.Refresh); err != nil {
				t.Fatal(err)
			}
			f.clock.Advance(session.ReuseGrace + time.Second)
			if _, err := f.m.Refresh(tok.Refresh); err == nil {
				t.Fatal("a reused token was accepted")
			}
		},
		"dropped for a newer one": func(t *testing.T, f *fixture, _ session.Tokens, _ string) {
			for range session.MaxAccountSessions {
				f.clock.Advance(time.Second)
				f.start(t)
			}
		},
		"ran out, swept by the next sign-in": func(t *testing.T, f *fixture, _ session.Tokens, _ string) {
			f.clock.Advance(lifetime)
			f.start(t)
		},
	}
	for name, end := range ways {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			tok := f.start(t)
			id := f.id(t, tok.Access)
			ended := f.m.Ended(id)
			if closed(ended) || !f.liveID(t, id) {
				t.Fatal("ended before it did")
			}
			end(t, f, tok, id)
			if !closed(ended) {
				t.Error("the channel is still open")
			}
			if f.liveID(t, id) || f.valid(tok.Access) {
				t.Error("the session is still live")
			}
			if !closed(f.m.Ended(id)) {
				t.Error("asking afterwards got an open channel")
			}
		})
	}
}

// Whoever is told of the end finds the session gone, never still there.
func TestEnded_IsToldAfterTheEnd(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for range 200 {
		tok := f.start(t)
		id := f.id(t, tok.Access)
		ended, stillValid := f.m.Ended(id), make(chan bool)
		go func() {
			<-ended
			stillValid <- f.valid(tok.Access)
		}()
		f.m.Revoke(id)
		if <-stillValid {
			t.Fatal("told of the end while the session still authenticated")
		}
	}
}

func TestEnded_StaysOpenThroughARefreshAndOtherSessionsEnds(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok, other := f.start(t), f.start(t)
	id := f.id(t, tok.Access)
	ended := f.m.Ended(id)
	if _, err := f.m.Refresh(tok.Refresh); err != nil {
		t.Fatal(err)
	}
	f.m.Revoke(f.id(t, other.Access))
	if closed(ended) || !f.liveID(t, id) {
		t.Error("the session ended")
	}
}

// What nothing announces is what Live is asked for.
func TestLive_NoticesWhatEndedDoesNotAnnounce(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(f *fixture){
		"ran out":      func(f *fixture) { f.clock.Advance(lifetime) },
		"epoch moved":  func(f *fixture) { f.epoch.Add(1) },
		"account gone": func(f *fixture) { f.epoch.Store(0) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			id := f.id(t, f.start(t).Access)
			f.clock.Advance(session.AccessTTL)
			if !f.liveID(t, id) {
				t.Fatal("not live once its access token ran out")
			}
			change(f)
			if f.liveID(t, id) {
				t.Error("still live")
			}
		})
	}
}

func TestEnded_CoversTheLocalCredential(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.id(t, f.local(t).Token)
	ended := f.m.Ended(id)
	f.m.RevokeAll()
	if !closed(ended) || f.liveID(t, id) {
		t.Error("the local credential's end was not told")
	}
}

func TestLive_SaysWhenTheAccountCannotBeRead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok := f.start(t)
	id := f.id(t, tok.Access)
	f.unreadable.Store(true)
	_, err := f.m.Live(t.Context(), id)
	wantUnavailable(t, "Live", err)
	f.unreadable.Store(false)
	if !f.liveID(t, id) {
		t.Error("the session did not survive")
	}
	f.unreadable.Store(true)
	f.m.Revoke(id)
	if f.liveID(t, id) {
		t.Error("an ended session is live")
	}
}
