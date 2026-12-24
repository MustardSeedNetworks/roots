// SPDX-License-Identifier: BUSL-1.1

// Package oidc is the OpenID Connect relying party: sign-in through an
// operator-configured identity provider (Entra ID, Okta, Authentik, Keycloak,
// Google) with the authorization-code flow, PKCE (S256), and a verified ID
// token.
//
// The mechanism ends at a verified [Identity]. Which issuers are trusted,
// whether an identity may sign in, and what role it gets are product policy.
// So are the cookie that binds a ceremony to the browser and every HTTP route.
//
// A [Provider] makes no network call until the first [Provider.Begin], so a
// configured but unused provider never contacts its issuer. Discovery must
// report exactly the configured issuer, and every endpoint must be HTTPS. The
// code exchange follows no redirect.
//
// A ceremony's state, nonce and PKCE verifier are random, live
// [CeremonyTTL], and are spent by the first [Provider.Complete] that names
// them, whether it succeeds or not. That is what makes a replayed state or a
// replayed ID token fail: the nonce it carries belongs to a ceremony that no
// longer exists. Ceremonies are held in memory, at most [MaxCeremonies] at
// once; a restart abandons any sign-in in flight.
//
// ID tokens are verified against the issuer's JWKS: signature with an
// asymmetric algorithm the issuer advertises (never none or HMAC), iss, aud
// and azp, exp and iat within [ClockSkew], nonce, and a non-empty sub. An
// unknown key ID refetches the JWKS, at most once per minute.
//
// [Provider.BeginReauth] starts a ceremony that asks the user to sign in
// again (prompt=login, max_age), for a product that re-confirms an already
// signed-in user before a sensitive action. Its Complete also requires an
// auth_time claim no earlier than the ceremony's start and within max_age,
// so an identity provider that answers from an existing session fails with
// [ErrStaleAuth] instead of passing.
package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

// Errors. Every failure wraps one of these, so a product can map it to a
// response without reading the message.
var (
	// ErrConfig: the Config cannot describe a safe relying party.
	ErrConfig = errors.New("oidc: invalid configuration")
	// ErrDiscovery: the issuer's discovery document or JWKS is unusable.
	ErrDiscovery = errors.New("oidc: discovery failed")
	// ErrCeremony: the state is unknown, expired, already spent or not the
	// one this browser started.
	ErrCeremony = errors.New("oidc: no matching sign-in in progress")
	// ErrTooManyCeremonies: MaxCeremonies sign-ins are already outstanding.
	ErrTooManyCeremonies = errors.New("oidc: too many sign-ins in progress")
	// ErrExchange: the token endpoint refused the code or answered nonsense.
	ErrExchange = errors.New("oidc: code exchange failed")
	// ErrIDToken: the ID token failed verification.
	ErrIDToken = errors.New("oidc: ID token rejected")
	// ErrStaleAuth: a re-authentication came back without a fresh auth_time.
	ErrStaleAuth = errors.New("oidc: the identity provider did not sign the user in again")
)

const (
	// CeremonyTTL is how long a started sign-in may take to come back.
	CeremonyTTL = 10 * time.Minute
	// MaxCeremonies bounds the sign-ins outstanding per provider, so an
	// unauthenticated login route cannot grow memory without limit.
	MaxCeremonies = 1024
	// ClockSkew is the tolerance on exp and iat.
	ClockSkew = 2 * time.Minute

	defaultGroupsClaim = "groups"
	defaultHTTPTimeout = 10 * time.Second
	defaultKeyRefetch  = time.Minute
	maxBodyBytes       = 1 << 20
	maxIDTokenBytes    = 64 << 10
	randomBytes        = 32
)

// Config describes one relying-party registration at one issuer.
type Config struct {
	// Issuer is the issuer identifier exactly as the provider reports it,
	// trailing slash included where it has one (Authentik does).
	Issuer       string
	ClientID     string
	ClientSecret string // empty for a public client
	// RedirectURL is the product's callback, registered at the provider.
	RedirectURL string
	// Scopes are requested beside "openid", which is always sent.
	// Empty means profile and email.
	Scopes []string
	// GroupsClaim names the ID token claim read into Identity.Groups.
	// Empty means "groups".
	GroupsClaim string
	// HTTPClient reaches the issuer. Nil means a client with a 10 s timeout
	// and the system roots; pass one with a private CA where needed.
	HTTPClient *http.Client
}

// Ceremony is a started sign-in. The product binds State to the browser
// (an HttpOnly cookie) and redirects the browser to AuthURL.
type Ceremony struct {
	State   string
	AuthURL string
	Expires time.Time
}

// Identity is a verified sign-in. Issuer and Subject together are the stable
// key; Email is profile data and must not be used to match accounts.
type Identity struct {
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	Groups        []string
	// AuthTime is when the user last authenticated at the provider (the
	// auth_time claim); zero when the token does not carry it.
	AuthTime time.Time
}

// Provider is the relying party for one Config. It is safe for concurrent use.
type Provider struct {
	cfg    Config
	scopes []string
	client *http.Client
	now    func() time.Time

	discoverMu sync.Mutex
	meta       *metadata // nil until discovery succeeds

	keys *keySet

	mu         sync.Mutex
	ceremonies map[string]pending
}

type pending struct {
	nonce    string
	verifier string
	expires  time.Time
	// began and maxAge are set for a re-authentication only (maxAge > 0).
	began  time.Time
	maxAge time.Duration
}

type metadata struct {
	Issuer           string   `json:"issuer"`
	AuthEndpoint     string   `json:"authorization_endpoint"`
	TokenEndpoint    string   `json:"token_endpoint"`
	JWKSURI          string   `json:"jwks_uri"`
	SigningAlgs      []string `json:"id_token_signing_alg_values_supported"`
	ChallengeMethods []string `json:"code_challenge_methods_supported"`
	TokenAuthMethods []string `json:"token_endpoint_auth_methods_supported"`

	algs       []string // SigningAlgs ∩ allowedAlgs
	postSecret bool     // client_secret_post instead of HTTP Basic
}

// New validates cfg. It does not contact the issuer.
func New(cfg Config) (*Provider, error) {
	if cfg.Issuer == "" || cfg.ClientID == "" || cfg.RedirectURL == "" {
		return nil, fmt.Errorf("%w: issuer, client ID and redirect URL are required", ErrConfig)
	}
	if err := requireHTTPS(cfg.Issuer); err != nil {
		return nil, fmt.Errorf("%w: issuer: %w", ErrConfig, err)
	}
	if err := requireHTTPS(cfg.RedirectURL); err != nil {
		return nil, fmt.Errorf("%w: redirect URL: %w", ErrConfig, err)
	}
	scopes := []string{"openid"}
	if len(cfg.Scopes) == 0 {
		scopes = append(scopes, "profile", "email")
	}
	for _, s := range cfg.Scopes {
		if s != "openid" && !slices.Contains(scopes, s) {
			scopes = append(scopes, s)
		}
	}
	if cfg.GroupsClaim == "" {
		cfg.GroupsClaim = defaultGroupsClaim
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	p := &Provider{
		cfg:        cfg,
		scopes:     scopes,
		client:     client,
		now:        time.Now,
		ceremonies: map[string]pending{},
	}
	p.keys = &keySet{fetch: p.fetchKeys, minRefetch: defaultKeyRefetch, now: p.clock}
	return p, nil
}

// Issuer returns the configured issuer identifier.
func (p *Provider) Issuer() string { return p.cfg.Issuer }

// Begin starts a sign-in. The first call fetches the issuer's discovery
// document.
func (p *Provider) Begin(ctx context.Context) (Ceremony, error) {
	return p.begin(ctx, 0)
}

// BeginReauth starts a ceremony that makes the user authenticate at the
// provider again: it sends prompt=login and max_age, and its Complete
// refuses, with [ErrStaleAuth], an ID token whose auth_time is missing,
// earlier than this call, or older than maxAge. maxAge is rounded down to
// whole seconds and must be at least one second.
func (p *Provider) BeginReauth(ctx context.Context, maxAge time.Duration) (Ceremony, error) {
	if maxAge < time.Second {
		return Ceremony{}, fmt.Errorf("%w: max age must be at least one second", ErrConfig)
	}
	return p.begin(ctx, maxAge)
}

func (p *Provider) begin(ctx context.Context, maxAge time.Duration) (Ceremony, error) {
	meta, err := p.discover(ctx)
	if err != nil {
		return Ceremony{}, err
	}
	state, nonce, verifier := randomString(), randomString(), randomString()
	expires := p.clock().Add(CeremonyTTL)

	p.mu.Lock()
	now := p.clock()
	for s, c := range p.ceremonies {
		if now.After(c.expires) {
			delete(p.ceremonies, s)
		}
	}
	if len(p.ceremonies) >= MaxCeremonies {
		p.mu.Unlock()
		return Ceremony{}, ErrTooManyCeremonies
	}
	p.ceremonies[state] = pending{nonce: nonce, verifier: verifier, expires: expires, began: now, maxAge: maxAge}
	p.mu.Unlock()

	challenge := sha256.Sum256([]byte(verifier))
	auth, err := url.Parse(meta.AuthEndpoint)
	if err != nil {
		return Ceremony{}, fmt.Errorf("%w: authorization endpoint: %w", ErrDiscovery, err)
	}
	q := auth.Query()
	q.Set("response_type", "code")
	q.Set("client_id", p.cfg.ClientID)
	q.Set("redirect_uri", p.cfg.RedirectURL)
	q.Set("scope", strings.Join(p.scopes, " "))
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:]))
	q.Set("code_challenge_method", "S256")
	if maxAge > 0 {
		q.Set("prompt", "login")
		q.Set("max_age", strconv.FormatInt(int64(maxAge/time.Second), 10))
	}
	auth.RawQuery = q.Encode()
	return Ceremony{State: state, AuthURL: auth.String(), Expires: expires}, nil
}

// Complete finishes a sign-in. boundState is the state the product bound to
// this browser at Begin; returnedState and code are the callback's query
// parameters. The ceremony is spent whatever the outcome.
func (p *Provider) Complete(ctx context.Context, boundState, returnedState, code string) (*Identity, error) {
	p.mu.Lock()
	c, ok := p.ceremonies[boundState]
	delete(p.ceremonies, boundState)
	p.mu.Unlock()
	if !ok || p.clock().After(c.expires) ||
		subtle.ConstantTimeCompare([]byte(boundState), []byte(returnedState)) != 1 {
		return nil, ErrCeremony
	}
	if code == "" {
		return nil, fmt.Errorf("%w: no authorization code", ErrExchange)
	}
	meta, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := p.exchange(ctx, meta, code, c.verifier)
	if err != nil {
		return nil, err
	}
	id, err := p.verify(ctx, meta, raw, c.nonce)
	if err != nil || c.maxAge == 0 {
		return id, err
	}
	// The ceremony began at c.began, so a sign-in it caused cannot predate
	// it; one that does was answered from an existing session.
	now := p.clock()
	switch {
	case id.AuthTime.IsZero():
		return nil, fmt.Errorf("%w: no auth_time", ErrStaleAuth)
	case id.AuthTime.Before(c.began.Add(-ClockSkew)):
		return nil, fmt.Errorf("%w: auth_time predates the request", ErrStaleAuth)
	case now.Sub(id.AuthTime) > c.maxAge+ClockSkew:
		return nil, fmt.Errorf("%w: auth_time is older than max_age", ErrStaleAuth)
	}
	return id, nil
}

func (p *Provider) clock() time.Time { return p.now() }

func (p *Provider) discover(ctx context.Context) (*metadata, error) {
	p.discoverMu.Lock()
	defer p.discoverMu.Unlock()
	if p.meta != nil {
		return p.meta, nil
	}
	var m metadata
	wellKnown := strings.TrimSuffix(p.cfg.Issuer, "/") + "/.well-known/openid-configuration"
	if err := p.getJSON(ctx, wellKnown, &m); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDiscovery, err)
	}
	if m.Issuer != p.cfg.Issuer {
		return nil, fmt.Errorf("%w: discovery reports issuer %q, configured %q", ErrDiscovery, m.Issuer, p.cfg.Issuer)
	}
	for name, u := range map[string]string{
		"authorization_endpoint": m.AuthEndpoint,
		"token_endpoint":         m.TokenEndpoint,
		"jwks_uri":               m.JWKSURI,
	} {
		if err := requireHTTPS(u); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrDiscovery, name, err)
		}
	}
	if len(m.ChallengeMethods) > 0 && !slices.Contains(m.ChallengeMethods, "S256") {
		return nil, fmt.Errorf("%w: issuer does not support PKCE S256", ErrDiscovery)
	}
	advertised := m.SigningAlgs
	if len(advertised) == 0 {
		advertised = []string{"RS256"} // the OIDC Discovery default
	}
	for _, a := range advertised {
		if slices.Contains(allowedAlgs, a) {
			m.algs = append(m.algs, a)
		}
	}
	if len(m.algs) == 0 {
		return nil, fmt.Errorf("%w: issuer signs ID tokens only with %v", ErrDiscovery, advertised)
	}
	m.postSecret = len(m.TokenAuthMethods) > 0 &&
		!slices.Contains(m.TokenAuthMethods, "client_secret_basic") &&
		slices.Contains(m.TokenAuthMethods, "client_secret_post")
	p.meta = &m
	return p.meta, nil
}

// tokenErrors are the codes of RFC 6749 §5.2. Nothing else of a refusal is
// passed on: the rest is the provider's own text.
var tokenErrors = []string{
	"invalid_request", "invalid_client", "invalid_grant", "unauthorized_client",
	"unsupported_grant_type", "invalid_scope",
}

func (p *Provider) exchange(ctx context.Context, meta *metadata, code, verifier string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {p.cfg.RedirectURL},
		"code_verifier": {verifier},
	}
	basic := p.cfg.ClientSecret != "" && !meta.postSecret
	if !basic {
		form.Set("client_id", p.cfg.ClientID)
		if p.cfg.ClientSecret != "" {
			form.Set("client_secret", p.cfg.ClientSecret)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrExchange, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic {
		// RFC 6749 §2.3.1: form-encode both halves before Basic encoding.
		req.SetBasicAuth(url.QueryEscape(p.cfg.ClientID), url.QueryEscape(p.cfg.ClientSecret))
	}
	// A 307 or 308 would resend the code, the verifier and a client secret
	// posted in the form to wherever it points.
	client := *p.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrExchange, redact.RequestError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return "", fmt.Errorf("%w: status %d: the token endpoint redirected", ErrExchange, resp.StatusCode)
	}

	var body struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	if err := decodeBounded(resp.Body, &body); err != nil {
		return "", fmt.Errorf("%w: status %d: %w", ErrExchange, resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		code := "no known error code"
		if slices.Contains(tokenErrors, body.Error) {
			code = body.Error
		}
		return "", fmt.Errorf("%w: status %d: %s", ErrExchange, resp.StatusCode, code)
	}
	if body.IDToken == "" {
		return "", fmt.Errorf("%w: no id_token in the response", ErrExchange)
	}
	return body.IDToken, nil
}

func (p *Provider) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %s", redact.Address(u), redact.RequestError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", redact.Address(u), resp.StatusCode)
	}
	if err := decodeBounded(resp.Body, v); err != nil {
		return fmt.Errorf("GET %s: %w", redact.Address(u), err)
	}
	return nil
}

func decodeBounded(r io.Reader, v any) error {
	b, err := io.ReadAll(io.LimitReader(r, maxBodyBytes+1))
	if err != nil {
		return err
	}
	if len(b) > maxBodyBytes {
		return fmt.Errorf("response exceeds %d bytes", maxBodyBytes)
	}
	return json.Unmarshal(b, v)
}

// requireHTTPS does not quote raw, which can hold a user name and a password.
func requireHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("not an https URL")
	}
	return nil
}

func randomString() string {
	b := make([]byte, randomBytes)
	_, _ = rand.Read(b) // crypto/rand.Read never fails (Go 1.24+)
	return base64.RawURLEncoding.EncodeToString(b)
}
