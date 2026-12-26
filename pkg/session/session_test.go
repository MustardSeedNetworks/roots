// SPDX-License-Identifier: BUSL-1.1

package session_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/MustardSeedNetworks/roots/pkg/csrf"
	"github.com/MustardSeedNetworks/roots/pkg/session"
)

const (
	issuer   = "stem"
	prefix   = "stem"
	lifetime = 24 * time.Hour
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type fixture struct {
	m     *session.Manager
	csrf  *csrf.Manager
	clock *clock
	// epoch is "admin"'s; every other account's is in epochs, and an account
	// missing from it does not exist.
	epoch atomic.Uint64
	// unreadable makes every account's epoch an error, as a locked database does.
	unreadable atomic.Bool
	mu         sync.Mutex
	epochs     map[string]uint64
	key        []byte
}

var errLocked = errors.New("database is locked")

func (f *fixture) epochOf(_ context.Context, account string) (uint64, error) {
	if f.unreadable.Load() {
		return 0, errLocked
	}
	if account == "admin" {
		return f.epoch.Load(), nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.epochs[account], nil
}

func (f *fixture) setEpoch(account string, epoch uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.epochs[account] = epoch
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key, err := session.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		csrf:   csrf.NewManager(),
		clock:  &clock{now: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)},
		epochs: make(map[string]uint64),
		key:    key,
	}
	t.Cleanup(f.csrf.Stop)
	f.epoch.Store(1)
	f.m, err = session.New(session.Config{
		Key:          key,
		Issuer:       issuer,
		CookiePrefix: prefix,
		Lifetime:     lifetime,
		Epoch:        f.epochOf,
		CSRF:         f.csrf,
		Now:          f.clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) start(t *testing.T) session.Tokens {
	t.Helper()
	tok, err := f.m.Start("admin")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return tok
}

func (f *fixture) valid(access string) bool {
	_, err := f.m.Authenticate(access)
	return err == nil
}

// browserCookie is what a browser sends back; the attributes are the ones
// the manager set.
func browserCookie(suffix, value string) *http.Cookie {
	return &http.Cookie{
		Name: prefix + suffix, Value: value, Path: "/",
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
}

// request carries tokens the way a browser does.
func request(t *testing.T, tok session.Tokens, access, refresh bool) *http.Request {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/logout", nil)
	if access {
		r.AddCookie(browserCookie("_access", tok.Access))
	}
	if refresh {
		r.AddCookie(browserCookie("_refresh", tok.Refresh))
	}
	return r
}

func TestNew_RejectsBadConfig(t *testing.T) {
	t.Parallel()
	good := func() session.Config {
		return session.Config{
			Key: make([]byte, session.MinKeyBytes), Issuer: issuer, CookiePrefix: prefix,
			Lifetime: lifetime, Epoch: func(context.Context, string) (uint64, error) { return 1, nil }, CSRF: nil, Now: nil,
		}
	}
	mgr := csrf.NewManager()
	t.Cleanup(mgr.Stop)
	tests := []struct {
		name   string
		mutate func(*session.Config)
	}{
		{"short key", func(c *session.Config) { c.Key = make([]byte, session.MinKeyBytes-1) }},
		{"no issuer", func(c *session.Config) { c.Issuer = "" }},
		{"no cookie prefix", func(c *session.Config) { c.CookiePrefix = "" }},
		{"lifetime not above access ttl", func(c *session.Config) { c.Lifetime = session.AccessTTL }},
		{"no epoch source", func(c *session.Config) { c.Epoch = nil }},
		{"no csrf manager", func(c *session.Config) { c.CSRF = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := good()
			cfg.CSRF = mgr
			tt.mutate(&cfg)
			if _, err := session.New(cfg); err == nil {
				t.Fatal("New accepted the config")
			}
		})
	}
	cfg := good()
	cfg.CSRF = mgr
	if _, err := session.New(cfg); err != nil {
		t.Fatalf("valid config refused: %v", err)
	}
}

func TestAuthenticate_AccessTokenLivesFifteenMinutes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok := f.start(t)

	claims, err := f.m.Authenticate(tok.Access)
	if err != nil {
		t.Fatalf("fresh token: %v", err)
	}
	if claims.Username != "admin" || claims.Epoch != 1 || claims.SessionID == "" {
		t.Errorf("claims = %+v", claims)
	}
	if got := tok.AccessExpires.Sub(f.clock.Now()); got != session.AccessTTL {
		t.Errorf("access lifetime = %v, want %v", got, session.AccessTTL)
	}

	f.clock.Advance(session.AccessTTL - time.Second)
	if !f.valid(tok.Access) {
		t.Fatal("token rejected before it expired")
	}
	f.clock.Advance(2 * time.Second)
	if f.valid(tok.Access) {
		t.Fatal("expired token accepted")
	}
}

func TestAuthenticate_RejectsForgedTokens(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	valid := f.start(t)
	claims, err := f.m.Authenticate(valid.Access)
	if err != nil {
		t.Fatal(err)
	}
	now := f.clock.Now()
	mint := func(method jwt.SigningMethod, key any, iss string) string {
		tok, signErr := jwt.NewWithClaims(method, jwt.MapClaims{
			"iss": iss, "sub": "admin", "sid": claims.SessionID, "epoch": 1,
			"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		}).SignedString(key)
		if signErr != nil {
			t.Fatal(signErr)
		}
		return tok
	}
	tests := []struct {
		name  string
		token string
	}{
		{"empty", ""},
		{"garbage", "not.a.jwt"},
		{"unsigned", mint(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, issuer)},
		{"other algorithm", mint(jwt.SigningMethodHS384, f.key, issuer)},
		{"other key", mint(jwt.SigningMethodHS256, make([]byte, session.MinKeyBytes), issuer)},
		{"other issuer", mint(jwt.SigningMethodHS256, f.key, "seed")},
		{"refresh token", valid.Refresh},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := f.m.Authenticate(tt.token); !errors.Is(err, session.ErrInvalidToken) {
				t.Fatalf("got %v, want ErrInvalidToken", err)
			}
		})
	}
	// The properly signed twin of the forged tokens is accepted, so the
	// failures above are about the forgery and not the claims.
	if !f.valid(mint(jwt.SigningMethodHS256, f.key, issuer)) {
		t.Fatal("a correctly signed token for a live session was refused")
	}
}

func TestRefresh_RotatesAndKeepsSessionEnd(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.start(t)

	f.clock.Advance(10 * time.Minute)
	second, err := f.m.Refresh(first.Refresh)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if second.Refresh == first.Refresh || second.Access == first.Access {
		t.Fatal("refresh did not rotate both tokens")
	}
	if !second.RefreshExpires.Equal(first.RefreshExpires) {
		t.Error("refreshing extended the session")
	}
	if !f.valid(second.Access) {
		t.Fatal("new access token rejected")
	}
}

func TestRefresh_CannotOutliveTheSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok := f.start(t)
	for range int(lifetime/session.AccessTTL) - 1 {
		f.clock.Advance(session.AccessTTL)
		var err error
		if tok, err = f.m.Refresh(tok.Refresh); err != nil {
			t.Fatalf("Refresh inside the session: %v", err)
		}
	}
	// One last access token must not outlast the session.
	if remaining := tok.AccessExpires.Sub(f.clock.Now()); remaining > session.AccessTTL {
		t.Errorf("access token outlives its window: %v", remaining)
	}
	f.clock.Advance(session.AccessTTL)
	if _, err := f.m.Refresh(tok.Refresh); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("refresh past the session end: got %v", err)
	}
	if f.valid(tok.Access) {
		t.Fatal("access token valid past the session end")
	}
}

func TestRefresh_RaceWindowIsBenignButTheftEndsTheSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.start(t)
	second, err := f.m.Refresh(first.Refresh)
	if err != nil {
		t.Fatal(err)
	}

	// Presented again at once: the loser of a two-tab race. Refused, but the
	// session and its newest tokens survive.
	if _, err = f.m.Refresh(first.Refresh); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("reused refresh token: got %v", err)
	}
	if !f.valid(second.Access) {
		t.Fatal("a benign race ended the session")
	}

	// Presented after the window: someone kept a copy. The session ends.
	f.clock.Advance(session.ReuseGrace + time.Second)
	if _, err = f.m.Refresh(first.Refresh); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("stale refresh token: got %v", err)
	}
	if f.valid(second.Access) {
		t.Fatal("access token survived detected refresh-token theft")
	}
	if _, err = f.m.Refresh(second.Refresh); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("newest refresh token survived theft: got %v", err)
	}
}

func TestRefresh_ConcurrentRedemptionsYieldOneWinner(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok := f.start(t)

	const callers = 16
	var won atomic.Int32
	var newest atomic.Value
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range callers {
		wg.Go(func() {
			<-start
			if next, err := f.m.Refresh(tok.Refresh); err == nil {
				won.Add(1)
				newest.Store(next)
			}
		})
	}
	close(start)
	wg.Wait()

	if got := won.Load(); got != 1 {
		t.Fatalf("%d concurrent refreshes succeeded, want 1", got)
	}
	winner, ok := newest.Load().(session.Tokens)
	if !ok || !f.valid(winner.Access) {
		t.Fatal("the winning session is not usable")
	}
}

func TestLogout(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		access       bool
		refresh      bool
		expireAccess bool
		wantUser     string
	}{
		{name: "both cookies", access: true, refresh: true, wantUser: "admin"},
		{name: "access only", access: true, wantUser: "admin"},
		{name: "refresh only", refresh: true, wantUser: "admin"},
		{name: "expired access token still names the session", access: true, expireAccess: true, wantUser: "admin"},
		{name: "no cookies"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			tok := f.start(t)
			other := f.start(t)
			key := csrf.SessionKey(tok.Access)
			if _, err := f.csrf.Generate(key); err != nil {
				t.Fatal(err)
			}
			if tt.expireAccess {
				f.clock.Advance(session.AccessTTL + time.Minute)
			}

			rec := httptest.NewRecorder()
			got := f.m.Logout(rec, request(t, tok, tt.access, tt.refresh))
			if got != tt.wantUser {
				t.Errorf("Logout returned %q, want %q", got, tt.wantUser)
			}
			cleared := 0
			for _, c := range rec.Result().Cookies() {
				if c.MaxAge < 0 && c.Value == "" {
					cleared++
				}
			}
			if cleared != 2 {
				t.Errorf("cleared %d cookies, want 2", cleared)
			}

			ended := tt.wantUser != ""
			if _, err := f.m.Refresh(tok.Refresh); (err != nil) != ended {
				t.Errorf("refresh after logout: err = %v, session should have ended = %v", err, ended)
			}
			if ended && f.csrf.Validate(key, "anything") == nil {
				t.Error("CSRF token survived logout")
			}
			if !tt.expireAccess && f.valid(tok.Access) == ended {
				t.Errorf("access token validity after logout = %v", !ended)
			}
			// Other sessions are untouched.
			if _, err := f.m.Authenticate(other.Access); err != nil && !tt.expireAccess {
				t.Errorf("logout ended another session: %v", err)
			}
		})
	}
}

func TestRevokeAll(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.start(t), f.start(t)
	f.m.RevokeAll()
	for i, tok := range []session.Tokens{a, b} {
		if f.valid(tok.Access) {
			t.Errorf("session %d access token survived RevokeAll", i)
		}
		if _, err := f.m.Refresh(tok.Refresh); err == nil {
			t.Errorf("session %d refresh token survived RevokeAll", i)
		}
	}
	if !f.valid(f.start(t).Access) {
		t.Fatal("a session started after RevokeAll is refused")
	}
}

func TestEpoch_ChangeEndsSessionsAndZeroFailsClosed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok := f.start(t)

	f.epoch.Store(0)
	if f.valid(tok.Access) {
		t.Fatal("token accepted though the account does not exist")
	}
	if _, err := f.m.Start("admin"); !errors.Is(err, session.ErrNoEpoch) {
		t.Fatalf("Start with no epoch: got %v", err)
	}

	f.epoch.Store(2) // password changed or recovery ran
	if f.valid(tok.Access) {
		t.Fatal("token from before the epoch bump accepted")
	}
	if _, err := f.m.Refresh(tok.Refresh); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("refresh after the epoch bump: got %v", err)
	}
	if !f.valid(f.start(t).Access) {
		t.Fatal("a fresh login at the new epoch is refused")
	}
}

func TestCookies(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok := f.start(t)
	rec := httptest.NewRecorder()
	f.m.SetCookies(rec, tok)

	cookies := rec.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("set %d cookies, want 2", len(cookies))
	}
	want := map[string]struct {
		value string
		ttl   time.Duration
	}{
		prefix + "_access":  {tok.Access, session.AccessTTL},
		prefix + "_refresh": {tok.Refresh, lifetime},
	}
	for _, c := range cookies {
		w, ok := want[c.Name]
		if !ok {
			t.Errorf("unexpected cookie %q", c.Name)
			continue
		}
		if c.Value != w.value {
			t.Errorf("%s value mismatch", c.Name)
		}
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
			t.Errorf("%s attributes: secure=%v httpOnly=%v sameSite=%v path=%q",
				c.Name, c.Secure, c.HttpOnly, c.SameSite, c.Path)
		}
		if got := time.Duration(c.MaxAge) * time.Second; got != w.ttl {
			t.Errorf("%s max-age = %v, want %v", c.Name, got, w.ttl)
		}
	}

	cleared := httptest.NewRecorder()
	f.m.ClearCookies(cleared)
	for _, c := range cleared.Result().Cookies() {
		if c.Value != "" || c.MaxAge >= 0 || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
			t.Errorf("clearing cookie %s = %+v", c.Name, c)
		}
	}
}

func TestTokenExtractionAndCSRFKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok := f.start(t)

	fromCookie := request(t, tok, true, false)
	fromBearer := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x", nil)
	fromBearer.Header.Set("Authorization", "Bearer "+tok.Access)
	both := request(t, session.Tokens{Access: "cookie-wins", Refresh: ""}, true, false)
	both.Header.Set("Authorization", "Bearer "+tok.Access)
	none := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x", nil)
	emptyBearer := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x", nil)
	emptyBearer.Header.Set("Authorization", "Bearer ")

	tests := []struct {
		name string
		req  *http.Request
		want string
		ok   bool
	}{
		{"cookie", fromCookie, tok.Access, true},
		{"bearer", fromBearer, tok.Access, true},
		{"cookie wins over bearer", both, "cookie-wins", true},
		{"nothing", none, "", false},
		{"empty bearer", emptyBearer, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := f.m.AccessToken(tt.req)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("AccessToken = %q, %v", got, ok)
			}
			key, hasKey := f.m.CSRFKey(tt.req)
			if hasKey != tt.ok || (tt.ok && key != csrf.SessionKey(tt.want)) {
				t.Fatalf("CSRFKey = %q, %v", key, hasKey)
			}
		})
	}
	if _, ok := f.m.RefreshToken(fromCookie); ok {
		t.Error("refresh token found on a request that has none")
	}
	if got, ok := f.m.RefreshToken(request(t, tok, false, true)); !ok || got != tok.Refresh {
		t.Error("refresh cookie not read")
	}
}

func TestRefreshRetiresTheOldCSRFToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok := f.start(t)
	oldKey := csrf.SessionKey(tok.Access)
	token, err := f.csrf.Generate(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.csrf.Validate(oldKey, token); err != nil {
		t.Fatal(err)
	}

	next, err := f.m.Refresh(tok.Refresh)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.csrf.Validate(oldKey, token); err == nil {
		t.Error("the replaced access token's CSRF token still validates")
	}
	newKey := csrf.SessionKey(next.Access)
	fresh, err := f.csrf.GetOrCreate(newKey)
	if err != nil || f.csrf.Validate(newKey, fresh) != nil {
		t.Errorf("the new access token cannot hold a CSRF token: %v", err)
	}
}

func TestSessionCapDropsTheOldest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	oldest := f.start(t)
	f.clock.Advance(time.Second)
	rest := make([]session.Tokens, 0, session.MaxAccountSessions-1)
	for range session.MaxAccountSessions - 1 {
		rest = append(rest, f.start(t))
		f.clock.Advance(time.Second)
	}
	if !f.valid(oldest.Access) {
		t.Fatal("session dropped before the cap")
	}
	newest := f.start(t)
	if f.valid(oldest.Access) {
		t.Fatal("oldest session survived the cap")
	}
	if !f.valid(rest[0].Access) || !f.valid(newest.Access) {
		t.Fatal("the cap dropped the wrong session")
	}
}

func TestExpiredSessionsAreSwept(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	old := f.start(t)
	f.clock.Advance(lifetime + time.Minute)
	if f.valid(old.Access) {
		t.Fatal("expired session accepted")
	}
	// Starting another session sweeps the first; its refresh token is gone.
	f.start(t)
	if _, err := f.m.Refresh(old.Refresh); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("refresh of an expired session: got %v", err)
	}
}

func TestConcurrentUseIsRaceFree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for i := range 16 {
		f.setEpoch(fmt.Sprintf("admin-%d", i), 1)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			tok, err := f.m.Start(fmt.Sprintf("admin-%d", i))
			if err != nil {
				t.Error(err)
				return
			}
			for range 5 {
				_, _ = f.m.Authenticate(tok.Access)
				if tok, err = f.m.Refresh(tok.Refresh); err != nil {
					return // a revocation ran: the only legitimate reason to fail
				}
			}
			rec := httptest.NewRecorder()
			f.m.Logout(rec, request(t, tok, true, true))
		})
	}
	wg.Go(f.m.RevokeAll)
	wg.Go(func() { f.m.RevokeAccount("admin-3") })
	wg.Go(func() { f.setEpoch("admin-5", 2) })
	wg.Wait()
}

func TestRefreshRetainsOnlyTwoHashesPerSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tok := f.start(t)
	for range 10 {
		var err error
		if tok, err = f.m.Refresh(tok.Refresh); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.m.RefreshEntries(); got != 2 {
		t.Fatalf("retained %d refresh hashes, want 2", got)
	}
	f.m.Revoke(mustClaims(t, f, tok).SessionID)
	if got := f.m.RefreshEntries(); got != 0 {
		t.Fatalf("retained %d refresh hashes after the session ended", got)
	}
}

func mustClaims(t *testing.T, f *fixture, tok session.Tokens) session.Claims {
	t.Helper()
	c, err := f.m.Authenticate(tok.Access)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
