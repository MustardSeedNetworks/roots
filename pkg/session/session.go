// SPDX-License-Identifier: BUSL-1.1

// Package session is the browser and API session shared by the products, one
// account or many: a short-lived access JWT plus a rotating refresh token,
// carried in HttpOnly, Secure, SameSite=Strict cookies.
//
// Sessions live in memory. A restart ends every session, which is the
// behaviour stem and trellis already have; a product that keeps its signing
// key across restarts still loses the refresh tokens, so nobody resumes a
// session the daemon no longer knows about.
//
// Revocation is an allow-list rather than a deny-list. An access token is
// honoured only while its session is live, so logging out, rotating away from
// a stolen refresh token or changing the password ends every token of that
// session at once, with no per-token list to grow.
//
// Every session belongs to one account, and that account's epoch is checked
// on every request, so a password change or recovery invalidates its sessions
// even if a product forgets to call [Manager.RevokeAccount]. The epoch is the
// product's: pkg/credstore's for a single-account product, a per-user token
// version for a multi-user one. Bounds are per account too, so one account's
// logins never evict another account's sessions.
//
// Two credentials sit beside the browser session, and neither adds a second
// way to authenticate. A pending second-factor token ([Manager.BeginSecondFactor])
// is opaque and accepted only by the second-factor step; it can never
// authenticate a request. A local credential ([Manager.IssueLocal]) is the
// bearer a daemon publishes for its own command line; it is a session of
// [KindLocal], verified by the same [Manager.Authenticate].
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/MustardSeedNetworks/roots/pkg/csrf"
)

const (
	// AccessTTL is how long an access token is valid. It is a constant, not a
	// knob: a leaked bearer is useful for at most this long.
	AccessTTL = 15 * time.Minute

	// EpochTimeout is how long reading an account's epoch may take.
	EpochTimeout = 5 * time.Second

	// MinKeyBytes is the shortest accepted signing key.
	MinKeyBytes = 32

	// maxAccountSessions bounds one account's browser sessions; past it that
	// account's oldest is dropped. A person has a handful of browsers, so
	// reaching it means a script or a leaked password, and only that account
	// pays.
	maxAccountSessions = 32

	// maxSessions bounds memory across accounts. Reaching it takes this many
	// sessions spread over at least maxSessions/maxAccountSessions accounts;
	// past it the oldest browser session of any account is dropped.
	maxSessions = 4096

	// reuseGrace is how long a rotated-out refresh token is treated as a
	// benign race (two tabs refreshing at once) rather than theft.
	reuseGrace = 10 * time.Second

	refreshBytes = 32
	idBytes      = 16
	pendingBytes = 32
)

var (
	// ErrInvalidToken covers every reason a token is not honoured: malformed,
	// wrong signature, expired, session ended, or account epoch changed.
	ErrInvalidToken = errors.New("invalid session token")
	// ErrRotated refuses a refresh token that another request redeemed within
	// the last few seconds: two tabs refreshed at once, and the browser already
	// holds or is about to receive the new one. It is an [ErrInvalidToken], so
	// it is refused wherever that is, but the session it names is still live.
	ErrRotated = fmt.Errorf("%w: just replaced by another refresh", ErrInvalidToken)
	// ErrNoEpoch is returned when a session is asked for and the account does
	// not exist.
	ErrNoEpoch = errors.New("session: no such account")
	// ErrUnavailable is returned when the account cannot be read just now, such
	// as from a locked database, so nothing can be said about the session. It
	// refuses the request and ends nothing. It is no [ErrInvalidToken]: answer
	// it 503, because a page takes a 401 for the end of its session.
	ErrUnavailable = errors.New("session: the account cannot be read")
)

// Config is the product's policy.
type Config struct {
	// Key signs access tokens (HMAC-SHA256), at least [MinKeyBytes] long. A
	// random key per start is fine; see [NewKey].
	Key []byte
	// Issuer names the product in the token ("stem").
	Issuer string
	// CookiePrefix names the cookies: "<prefix>_access" and "<prefix>_refresh".
	CookiePrefix string
	// Lifetime is the absolute life of a session from login. Refreshing never
	// extends it.
	Lifetime time.Duration
	// Epoch returns the named account's current epoch: credstore.Account.Epoch
	// for a single-account product, the user's token version for a multi-user
	// one. It returns 0 without an error when the account does not exist or may
	// not sign in, which ends its sessions, and an error when it cannot tell,
	// which ends none; see [ErrUnavailable]. It is called once per authenticated
	// request and never with the manager's lock held, so it may read a
	// database. ctx ends after [EpochTimeout].
	Epoch func(ctx context.Context, account string) (uint64, error)
	// CSRF holds the per-session CSRF tokens. The session retires a token's
	// entry when the access token behind it is replaced or revoked.
	CSRF *csrf.Manager

	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

func (c Config) validate() error {
	switch {
	case len(c.Key) < MinKeyBytes:
		return fmt.Errorf("session: key must be at least %d bytes", MinKeyBytes)
	case c.Issuer == "":
		return errors.New("session: issuer required")
	case c.CookiePrefix == "":
		return errors.New("session: cookie prefix required")
	case c.Lifetime <= AccessTTL:
		return errors.New("session: lifetime must exceed the access token lifetime")
	case c.Epoch == nil:
		return errors.New("session: epoch source required")
	case c.CSRF == nil:
		return errors.New("session: CSRF manager required")
	}
	return nil
}

// NewKey returns a fresh random signing key.
func NewKey() ([]byte, error) {
	key := make([]byte, MinKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("session: generate key: %w", err)
	}
	return key, nil
}

// Tokens is what a login or a refresh hands back. Set them with
// [Manager.SetCookies], or return Access to an API client.
type Tokens struct {
	Access        string
	AccessExpires time.Time
	Refresh       string
	// RefreshExpires is the end of the session.
	RefreshExpires time.Time
}

// Kind is what opened a session.
type Kind uint8

const (
	// KindBrowser is a session opened by a completed login.
	KindBrowser Kind = iota + 1
	// KindLocal is the daemon's credential for its own command line.
	KindLocal
)

// claim is the kind's value in the token. A browser token carries none, so
// a token without the claim can only ever match a browser session.
func (k Kind) claim() string {
	if k == KindLocal {
		return "local"
	}
	return ""
}

// Claims is a verified access token.
type Claims struct {
	Username  string
	SessionID string
	Epoch     uint64
	Expires   time.Time
	Kind      Kind
}

type claims struct {
	jwt.RegisteredClaims

	SessionID string `json:"sid"`
	Epoch     uint64 `json:"epoch"`
	Kind      string `json:"knd,omitempty"`
}

type session struct {
	id       string
	kind     Kind
	username string
	epoch    uint64
	created  time.Time
	expires  time.Time
	// csrfKey is the CSRF session key of the newest access token.
	csrfKey string
	// current and previous are the two refresh-token hashes kept: the one
	// that may be redeemed, and the one just rotated away from.
	current   string
	previous  string
	rotatedAt time.Time
	// ended is closed when the session ends.
	ended chan struct{}
}

// Manager issues, verifies and revokes sessions. Create it with [New]; it is
// safe for concurrent use.
type Manager struct {
	cfg Config
	now func() time.Time

	mu       sync.Mutex
	sessions map[string]*session // by session id, every kind
	refresh  map[string]string   // refresh-token hash -> session id
	pending  map[string]*pending // pending second-factor token hash -> state
}

// New returns a manager with the given policy.
func New(cfg Config) (*Manager, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	m := &Manager{
		cfg:      cfg,
		now:      cfg.Now,
		sessions: make(map[string]*session),
		refresh:  make(map[string]string),
		pending:  make(map[string]*pending),
	}
	if m.now == nil {
		m.now = time.Now
	}
	return m, nil
}

// epoch reads account's epoch. Its error is an [ErrUnavailable].
func (m *Manager) epoch(account string) (uint64, error) {
	return m.epochWithin(context.Background(), account)
}

func (m *Manager) epochWithin(ctx context.Context, account string) (uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, EpochTimeout)
	defer cancel()
	epoch, err := m.cfg.Epoch(ctx, account)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return epoch, nil
}

// epochToStart is the epoch a new credential for account is opened in.
func (m *Manager) epochToStart(account string) (uint64, error) {
	epoch, err := m.epoch(account)
	if err == nil && epoch == 0 {
		err = ErrNoEpoch
	}
	return epoch, err
}

// Start opens a session for username after a completed login. An account with
// a second factor enrolled signs in through [Manager.BeginSecondFactor] and
// [Manager.FinishSecondFactor] instead.
func (m *Manager) Start(username string) (Tokens, error) {
	epoch, err := m.epochToStart(username)
	if err != nil {
		return Tokens{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.startLocked(username, epoch, m.now())
}

func (m *Manager) startLocked(username string, epoch uint64, now time.Time) (Tokens, error) {
	id, err := randomText(idBytes)
	if err != nil {
		return Tokens{}, err
	}
	s := &session{id: id, kind: KindBrowser, username: username, epoch: epoch, created: now, expires: now.Add(m.cfg.Lifetime), ended: make(chan struct{})}
	m.sweepLocked(now)
	m.makeRoomLocked(KindBrowser, username, maxAccountSessions, maxSessions)
	m.sessions[id] = s
	return m.issueLocked(s, now)
}

// Refresh redeems a refresh token for a new access token and a new refresh
// token. Each refresh token works once. Presenting one that was already
// rotated away is refused with [ErrRotated] inside the short race window, which
// starts at the rotation and which asking again does not move. After it, the
// token is treated as stolen and the whole session ends. Only the last token
// rotated away is remembered. An account that cannot be read is refused with
// [ErrUnavailable] and the token stays good. A handler for browsers wants
// [Manager.RefreshCookies].
func (m *Manager) Refresh(refreshToken string) (Tokens, error) {
	hash := hashToken(refreshToken)
	account, ok := m.refreshAccount(hash)
	if !ok {
		return Tokens{}, ErrInvalidToken
	}
	epoch, err := m.epoch(account)
	if err != nil {
		return Tokens{}, err
	}
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked(now)
	s := m.sessions[m.refresh[hash]]
	if s == nil {
		return Tokens{}, ErrInvalidToken
	}
	if epoch == 0 || epoch != s.epoch {
		m.endLocked(s)
		return Tokens{}, ErrInvalidToken
	}
	if hash != s.current {
		if now.Sub(s.rotatedAt) <= reuseGrace {
			return Tokens{}, ErrRotated
		}
		m.endLocked(s)
		return Tokens{}, ErrInvalidToken
	}
	return m.issueLocked(s, now)
}

// refreshAccount names the account behind a refresh-token hash, so its epoch
// can be read before the lock is taken. Refresh looks the hash up again under
// the lock; a session's account never changes, so the two agree.
func (m *Manager) refreshAccount(hash string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[m.refresh[hash]]
	if s == nil {
		return "", false
	}
	return s.username, true
}

// issueLocked mints the token pair for s and rotates its refresh token.
func (m *Manager) issueLocked(s *session, now time.Time) (Tokens, error) {
	jti, err := randomText(idBytes)
	if err != nil {
		return Tokens{}, err
	}
	refresh, err := randomText(refreshBytes)
	if err != nil {
		return Tokens{}, err
	}
	accessExp := now.Add(AccessTTL)
	if accessExp.After(s.expires) {
		accessExp = s.expires
	}
	access, err := m.signLocked(s, jti, now, accessExp)
	if err != nil {
		return Tokens{}, err
	}

	delete(m.refresh, s.previous)
	s.previous, s.rotatedAt = s.current, now
	s.current = hashToken(refresh)
	m.refresh[s.current] = s.id

	return Tokens{Access: access, AccessExpires: accessExp, Refresh: refresh, RefreshExpires: s.expires}, nil
}

// signLocked mints s's access token and makes it the one s's CSRF entry is
// keyed to, retiring the entry of the token it replaces.
func (m *Manager) signLocked(s *session, jti string, now, expires time.Time) (string, error) {
	access, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    m.cfg.Issuer,
			Subject:   s.username,
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
		SessionID: s.id,
		Epoch:     s.epoch,
		Kind:      s.kind.claim(),
	}).SignedString(m.cfg.Key)
	if err != nil {
		return "", fmt.Errorf("session: sign access token: %w", err)
	}
	if s.csrfKey != "" {
		m.cfg.CSRF.Revoke(s.csrfKey)
	}
	s.csrfKey = csrf.SessionKey(access)
	return access, nil
}

// Authenticate verifies an access token or a local credential and returns who
// it speaks for. It is the only check either passes; a pending second-factor
// token never does. When the account cannot be read, a token that is good
// otherwise gets [ErrUnavailable].
func (m *Manager) Authenticate(access string) (Claims, error) {
	c, err := m.parse(access, true)
	if err != nil {
		return Claims{}, err
	}
	epoch, epochErr := m.epoch(c.Subject)

	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[c.SessionID]
	if s == nil || !m.now().Before(s.expires) ||
		c.Epoch != s.epoch || c.Subject != s.username || c.Kind != s.kind.claim() {
		return Claims{}, ErrInvalidToken
	}
	if epochErr != nil {
		return Claims{}, epochErr
	}
	if epoch == 0 || epoch != s.epoch {
		return Claims{}, ErrInvalidToken
	}
	return Claims{Username: s.username, SessionID: s.id, Epoch: s.epoch, Expires: c.ExpiresAt.Time, Kind: s.kind}, nil
}

// parse verifies an access token's signature and issuer, and its lifetime
// when checkTime is set. Logout skips the lifetime so an expired token can
// still name the session to end.
func (m *Manager) parse(access string, checkTime bool) (*claims, error) {
	opts := []jwt.ParserOption{
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(m.cfg.Issuer),
		jwt.WithTimeFunc(m.now),
	}
	if checkTime {
		opts = append(opts, jwt.WithExpirationRequired())
	} else {
		opts = append(opts, jwt.WithoutClaimsValidation())
	}
	c := new(claims)
	tok, err := jwt.ParseWithClaims(access, c, func(*jwt.Token) (any, error) { return m.cfg.Key, nil }, opts...)
	if err != nil || !tok.Valid {
		return nil, ErrInvalidToken
	}
	if !checkTime && c.Issuer != m.cfg.Issuer {
		return nil, ErrInvalidToken
	}
	return c, nil
}

// Revoke ends the session with the given id. Unknown ids are ignored.
func (m *Manager) Revoke(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[sessionID]; s != nil {
		m.endLocked(s)
	}
}

// RevokeAccount ends every session, local credential and pending
// second-factor step of one account, for its password change, a change to its
// role, or its removal. Other accounts are untouched. account is matched
// exactly, so products pass their canonical stored name everywhere. A
// second-factor step already past its claim can still open a session after
// this returns; moving the account's epoch is what guarantees nothing older
// survives, and this ends the rest at once.
func (m *Manager) RevokeAccount(account string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.username == account {
			m.endLocked(s)
		}
	}
	for hash, p := range m.pending {
		if p.username == account {
			delete(m.pending, hash)
		}
	}
}

// RevokeAll ends every session, local credential and pending second-factor
// step of every account, for a recovery or a replaced signing policy.
func (m *Manager) RevokeAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		m.endLocked(s)
	}
	clear(m.pending)
}

func (m *Manager) endLocked(s *session) {
	delete(m.sessions, s.id)
	if s.current != "" {
		delete(m.refresh, s.current)
		delete(m.refresh, s.previous)
	}
	if s.csrfKey != "" {
		m.cfg.CSRF.Revoke(s.csrfKey)
	}
	close(s.ended)
}

// Ended returns a channel that closes when the session with the given id ends:
// by logout, revocation, a reused refresh token, or to make room for another.
// It is closed already when no such session is live, so nothing is missed
// between authenticating a request and asking. Once it is closed the session
// authenticates nothing. Closing waits for nobody, so ending a session never
// depends on who listens.
//
// A session that merely ran out, or whose account's epoch moved without
// [Manager.RevokeAccount], ends when it is next noticed. Something that
// outlives its request, such as an event stream, asks [Manager.Live] now and
// then as well.
func (m *Manager) Ended(sessionID string) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[sessionID]; s != nil {
		return s.ended
	}
	ended := make(chan struct{})
	close(ended)
	return ended
}

// Live reports whether the session with the given id would still authenticate,
// whatever became of the access token it was asked with: it has not ended or
// run out, and its account's epoch has not moved. When the account cannot be
// read the answer is [ErrUnavailable], and the session may be either: look at
// the error first, the bool beside it is always false.
func (m *Manager) Live(ctx context.Context, sessionID string) (bool, error) {
	m.mu.Lock()
	s := m.sessions[sessionID]
	m.mu.Unlock()
	if s == nil {
		return false, nil
	}
	// A session's account never changes, so it is read without the lock.
	epoch, epochErr := m.epochWithin(ctx, s.username)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[sessionID] != s || !m.now().Before(s.expires) {
		return false, nil
	}
	return epoch != 0 && epoch == s.epoch, epochErr
}

func (m *Manager) sweepLocked(now time.Time) {
	for _, s := range m.sessions {
		if !now.Before(s.expires) {
			m.endLocked(s)
		}
	}
}

// makeRoomLocked drops a session of kind so one more fits: account's oldest
// when account holds perAccount of them, otherwise the oldest of any account
// when there are total of them. Bounds are per kind, so browser logins never
// evict a local credential and a republished local credential never evicts a
// browser.
func (m *Manager) makeRoomLocked(kind Kind, account string, perAccount, total int) {
	var n, mine int
	var oldest, oldestMine *session
	for _, s := range m.sessions {
		if s.kind != kind {
			continue
		}
		n++
		if oldest == nil || s.created.Before(oldest.created) {
			oldest = s
		}
		if s.username == account {
			mine++
			if oldestMine == nil || s.created.Before(oldestMine.created) {
				oldestMine = s
			}
		}
	}
	switch {
	case mine >= perAccount:
		m.endLocked(oldestMine)
	case n >= total:
		m.endLocked(oldest)
	}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomText(n int) (string, error) {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("session: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
