// SPDX-License-Identifier: BUSL-1.1

package stepup_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/lockout"
	"github.com/MustardSeedNetworks/roots/pkg/session"
	"github.com/MustardSeedNetworks/roots/pkg/stepup"
)

const (
	storedHash  = "the-password"
	maxFailures = 3
	client      = "192.0.2.1"
	header      = "X-Test-Step-Up"
)

var (
	browserA = session.Claims{Username: "admin", SessionID: "session-a", Kind: session.KindBrowser}
	browserB = session.Claims{Username: "admin", SessionID: "session-b", Kind: session.KindBrowser}
	local    = session.Claims{Username: "admin", SessionID: "session-local", Kind: session.KindLocal}
)

type fixture struct {
	store *stepup.Store
	now   time.Time
}

// newFixture is a store over a real guard whose hash check is a plain
// comparison, so a test spends no time on Argon2.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{now: time.Now()}
	clock := func() time.Time { return f.now }
	guard, err := lockout.New(lockout.Config{
		MaxFailures:           maxFailures,
		LockDuration:          15 * time.Minute,
		MaxVerifiesPerClient:  4,
		MaxConcurrentVerifies: 4,
		VerifyWait:            time.Second,
		Now:                   clock,
		Verify:                func(hash, plaintext string) (bool, error) { return hash == plaintext, nil },
	})
	if err != nil {
		t.Fatalf("lockout.New: %v", err)
	}
	f.store = stepup.New(guard, clock)
	return f
}

func (f *fixture) grant(t *testing.T, c session.Claims) string {
	t.Helper()
	token, expires, err := f.store.Grant(t.Context(), client, c, storedHash, storedHash)
	if err != nil {
		t.Fatalf("Grant: %v", err)
	}
	if got := expires.Sub(f.now); got != stepup.Lifetime {
		t.Fatalf("expires in %v, want %v", got, stepup.Lifetime)
	}
	return token
}

func TestTokenIsSingleUseAndBoundToItsSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	token := f.grant(t, browserA)
	for _, tc := range []struct {
		name   string
		claims session.Claims
		token  string
	}{
		{"empty token", browserA, ""},
		{"empty session", session.Claims{Kind: session.KindBrowser}, token},
		{"unknown token", browserA, "not-a-token"},
	} {
		if err := f.store.Redeem(tc.claims, tc.token); !errors.Is(err, stepup.ErrRequired) {
			t.Errorf("%s: got %v, want ErrRequired", tc.name, err)
		}
	}
	if err := f.store.Redeem(browserA, token); err != nil {
		t.Fatalf("first redemption: %v", err)
	}
	if err := f.store.Redeem(browserA, token); !errors.Is(err, stepup.ErrRequired) {
		t.Fatalf("second redemption: got %v, want ErrRequired", err)
	}
}

func TestTokenTriedByAnotherSessionIsSpent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	token := f.grant(t, browserA)
	if err := f.store.Redeem(browserB, token); !errors.Is(err, stepup.ErrRequired) {
		t.Fatalf("other session: got %v, want ErrRequired", err)
	}
	if err := f.store.Redeem(browserA, token); !errors.Is(err, stepup.ErrRequired) {
		t.Fatalf("a token another session tried must be spent: got %v", err)
	}
}

func TestTokenExpires(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	token := f.grant(t, browserA)
	f.now = f.now.Add(stepup.Lifetime)
	if err := f.store.Redeem(browserA, token); !errors.Is(err, stepup.ErrRequired) {
		t.Fatalf("expired token: got %v, want ErrRequired", err)
	}
}

func TestExpiredGrantsAreSwept(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.grant(t, browserA)
	f.grant(t, browserA)
	f.now = f.now.Add(stepup.Lifetime)
	f.grant(t, browserA)
	if got := f.store.Outstanding(); got != 1 {
		t.Fatalf("outstanding grants = %d, want 1 after the sweep", got)
	}
}

func TestWrongPasswordCountsTowardTheLock(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for range maxFailures {
		_, _, err := f.store.Grant(t.Context(), client, browserA, storedHash, "wrong")
		if !errors.Is(err, lockout.ErrInvalidCredentials) {
			t.Fatalf("wrong password: got %v, want ErrInvalidCredentials", err)
		}
	}
	if _, _, err := f.store.Grant(t.Context(), client, browserA, storedHash, storedHash); !errors.Is(err, lockout.ErrLocked) {
		t.Fatalf("after %d failures: got %v, want ErrLocked", maxFailures, err)
	}
}

func TestCorrectPasswordDoesNotForgiveEarlierFailures(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for range maxFailures - 1 {
		_, _, _ = f.store.Grant(t.Context(), client, browserA, storedHash, "wrong")
	}
	f.grant(t, browserA)
	_, _, _ = f.store.Grant(t.Context(), client, browserA, storedHash, "wrong")
	if _, _, err := f.store.Grant(t.Context(), client, browserA, storedHash, storedHash); !errors.Is(err, lockout.ErrLocked) {
		t.Fatalf("a successful step-up must not clear the shared count: got %v, want ErrLocked", err)
	}
}

func TestOnlyABrowserSessionCanStepUp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, c := range []session.Claims{local, {}, {SessionID: "x"}, {Kind: session.KindBrowser}} {
		if _, _, err := f.store.Grant(t.Context(), client, c, storedHash, storedHash); !errors.Is(err, stepup.ErrBrowserOnly) {
			t.Errorf("Grant(%+v): got %v, want ErrBrowserOnly", c, err)
		}
	}
}

func TestLocalCredentialNeedsNoToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.store.Redeem(local, ""); err != nil {
		t.Fatalf("local credential: %v", err)
	}
	if err := f.store.Redeem(session.Claims{SessionID: "x"}, "anything"); !errors.Is(err, stepup.ErrBrowserOnly) {
		t.Fatalf("unknown kind: got %v, want ErrBrowserOnly", err)
	}
}

// guarded wraps a handler that records whether it ran.
func guarded(f *fixture, authenticate func(*http.Request) (session.Claims, error)) (http.Handler, *bool, *error) {
	ran := new(bool)
	refused := new(error)
	h := f.store.Require(header, authenticate, func(_ http.ResponseWriter, _ *http.Request, err error) {
		*refused = err
	})(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { *ran = true }))
	return h, ran, refused
}

func TestRequire(t *testing.T) {
	t.Parallel()
	noSession := func(*http.Request) (session.Claims, error) { return session.Claims{}, session.ErrInvalidToken }
	unreadable := func(*http.Request) (session.Claims, error) { return session.Claims{}, session.ErrUnavailable }
	asBrowser := func(*http.Request) (session.Claims, error) { return browserA, nil }
	asLocal := func(*http.Request) (session.Claims, error) { return local, nil }

	for _, tc := range []struct {
		name         string
		method       string
		authenticate func(*http.Request) (session.Claims, error)
		withToken    bool
		want         error
	}{
		{"safe method passes without a session", http.MethodGet, noSession, false, nil},
		{"head passes", http.MethodHead, noSession, false, nil},
		{"options passes", http.MethodOptions, noSession, false, nil},
		{"API token or no session is refused", http.MethodPost, noSession, false, stepup.ErrBrowserOnly},
		{"account that cannot be read", http.MethodPost, unreadable, true, session.ErrUnavailable},
		{"local credential passes", http.MethodPost, asLocal, false, nil},
		{"browser without a token", http.MethodPost, asBrowser, false, stepup.ErrRequired},
		{"browser with its token", http.MethodDelete, asBrowser, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			h, ran, refused := guarded(f, tc.authenticate)
			r := httptest.NewRequestWithContext(t.Context(), tc.method, "/host-action", http.NoBody)
			if tc.withToken {
				r.Header.Set(header, f.grant(t, browserA))
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			if !errors.Is(*refused, tc.want) || *ran != (tc.want == nil) {
				t.Fatalf("ran=%v refused=%v, want refused=%v", *ran, *refused, tc.want)
			}
		})
	}
}

func TestRequireSpendsTheToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h, _, refused := guarded(f, func(*http.Request) (session.Claims, error) { return browserA, nil })
	token := f.grant(t, browserA)
	for i, want := range []error{nil, stepup.ErrRequired} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/host-action", http.NoBody)
		r.Header.Set(header, token)
		*refused = nil
		h.ServeHTTP(httptest.NewRecorder(), r)
		if !errors.Is(*refused, want) {
			t.Fatalf("request %d: refused=%v, want %v", i+1, *refused, want)
		}
	}
}

// productLock stands in for a product that keeps a failure count per user.
type productLock struct {
	calls    int
	failures map[string]int
}

func (p *productLock) verify(user, password string) func(context.Context) error {
	return func(context.Context) error {
		p.calls++
		if password != storedHash {
			p.failures[user]++
			return lockout.ErrInvalidCredentials
		}
		return nil
	}
}

func TestGrantVerifiedRunsTheProductCheck(t *testing.T) {
	t.Parallel()
	errProduct := errors.New("the product refused")
	for _, tc := range []struct {
		name       string
		claims     session.Claims
		verify     func(*productLock) func(context.Context) error
		wantErr    error
		wantCalls  int
		wantFailed int
		wantToken  bool
	}{
		{
			name: "correct password mints a token", claims: browserA,
			verify:    func(p *productLock) func(context.Context) error { return p.verify("admin", storedHash) },
			wantCalls: 1, wantToken: true,
		},
		{
			name: "wrong password is counted by the product and mints nothing", claims: browserA,
			verify:  func(p *productLock) func(context.Context) error { return p.verify("admin", "wrong") },
			wantErr: lockout.ErrInvalidCredentials, wantCalls: 1, wantFailed: 1,
		},
		{
			name: "the product's own refusal is returned as it is", claims: browserA,
			verify: func(p *productLock) func(context.Context) error {
				return func(context.Context) error { p.calls++; return errProduct }
			},
			wantErr: errProduct, wantCalls: 1,
		},
		{
			name: "a local credential is refused before the check", claims: local,
			verify:  func(p *productLock) func(context.Context) error { return p.verify("admin", storedHash) },
			wantErr: stepup.ErrBrowserOnly,
		},
		{
			name:    "a browser claim without a session is refused before the check",
			claims:  session.Claims{Username: "admin", Kind: session.KindBrowser},
			verify:  func(p *productLock) func(context.Context) error { return p.verify("admin", storedHash) },
			wantErr: stepup.ErrBrowserOnly,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			p := &productLock{failures: map[string]int{}}
			type ctxKey struct{}
			ctx := context.WithValue(t.Context(), ctxKey{}, tc.name)
			check := tc.verify(p)
			token, expires, err := f.store.GrantVerified(ctx, tc.claims, func(got context.Context) error {
				if got.Value(ctxKey{}) != tc.name {
					t.Error("verify did not get the caller's context")
				}
				return check(got)
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if p.calls != tc.wantCalls || p.failures["admin"] != tc.wantFailed {
				t.Errorf("product saw %d checks and %d failures, want %d and %d",
					p.calls, p.failures["admin"], tc.wantCalls, tc.wantFailed)
			}
			if got := f.store.Outstanding(); (got == 1) != tc.wantToken {
				t.Fatalf("outstanding grants = %d, want token %v", got, tc.wantToken)
			}
			if !tc.wantToken {
				if token != "" || !expires.IsZero() {
					t.Fatalf("refusal returned token %q expiring %v", token, expires)
				}
				return
			}
			if got := expires.Sub(f.now); got != stepup.Lifetime {
				t.Errorf("expires in %v, want %v", got, stepup.Lifetime)
			}
			if err = f.store.Redeem(tc.claims, token); err != nil {
				t.Fatalf("Redeem: %v", err)
			}
			if err = f.store.Redeem(tc.claims, token); !errors.Is(err, stepup.ErrRequired) {
				t.Fatalf("second Redeem: got %v, want ErrRequired", err)
			}
		})
	}
}

func TestGrantVerifiedFailuresDoNotTouchTheGuard(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := &productLock{failures: map[string]int{}}
	for range maxFailures + 1 {
		if _, _, err := f.store.GrantVerified(t.Context(), browserA, p.verify("admin", "wrong")); !errors.Is(
			err, lockout.ErrInvalidCredentials) {
			t.Fatalf("wrong password: got %v", err)
		}
	}
	if p.failures["admin"] != maxFailures+1 {
		t.Fatalf("product counted %d failures, want %d", p.failures["admin"], maxFailures+1)
	}
	// The guard never saw them, so Grant through it still succeeds.
	f.grant(t, browserA)
}

func TestGrantVerifiedWorksWithoutAGuard(t *testing.T) {
	t.Parallel()
	store := stepup.New(nil, nil)
	p := &productLock{failures: map[string]int{}}
	token, _, err := store.GrantVerified(t.Context(), browserA, p.verify("admin", storedHash))
	if err != nil {
		t.Fatalf("GrantVerified: %v", err)
	}
	if err = store.Redeem(browserA, token); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
}
