// SPDX-License-Identifier: BUSL-1.1

package oidc_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/MustardSeedNetworks/roots/pkg/oidc"
)

func newProvider(t *testing.T, idp *testIdP) *oidc.Provider {
	t.Helper()
	p, err := oidc.New(oidc.Config{
		Issuer:       idp.srv.URL,
		ClientID:     testClientID,
		ClientSecret: "s3cret",
		RedirectURL:  "https://seed.example.test/api/v1/sso/callback",
		HTTPClient:   idp.srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// login runs one whole ceremony and returns what Complete answered.
func login(t *testing.T, p *oidc.Provider, idp *testIdP) (*oidc.Identity, error) {
	t.Helper()
	c, err := p.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	code, state := idp.authorize(c.AuthURL)
	return p.Complete(t.Context(), c.State, state, code)
}

func TestCompleteVerifiesIDToken(t *testing.T) {
	t.Parallel()
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		claims  func(c jwt.MapClaims, idp *testIdP)
		sign    func(c jwt.MapClaims, idp *testIdP) string
		wantErr error
	}{
		{name: "valid token"},
		{
			name: "bad signature",
			sign: func(c jwt.MapClaims, idp *testIdP) string {
				tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
				tok.Header["kid"] = idp.kid
				s, _ := tok.SignedString(otherKey)
				return s
			},
			wantErr: oidc.ErrIDToken,
		},
		{
			name:    "wrong issuer",
			claims:  func(c jwt.MapClaims, _ *testIdP) { c["iss"] = "https://evil.example.test" },
			wantErr: oidc.ErrIDToken,
		},
		{
			name:    "wrong audience",
			claims:  func(c jwt.MapClaims, _ *testIdP) { c["aud"] = "another-client" },
			wantErr: oidc.ErrIDToken,
		},
		{
			name: "second audience without azp",
			claims: func(c jwt.MapClaims, _ *testIdP) {
				c["aud"] = []string{testClientID, "another-client"}
			},
			wantErr: oidc.ErrIDToken,
		},
		{
			name: "azp names another client",
			claims: func(c jwt.MapClaims, _ *testIdP) {
				c["aud"] = []string{testClientID, "another-client"}
				c["azp"] = "another-client"
			},
			wantErr: oidc.ErrIDToken,
		},
		{
			name:    "expired",
			claims:  func(c jwt.MapClaims, _ *testIdP) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
			wantErr: oidc.ErrIDToken,
		},
		{
			name:    "no expiry",
			claims:  func(c jwt.MapClaims, _ *testIdP) { delete(c, "exp") },
			wantErr: oidc.ErrIDToken,
		},
		{
			name:    "issued in the future",
			claims:  func(c jwt.MapClaims, _ *testIdP) { c["iat"] = time.Now().Add(time.Hour).Unix() },
			wantErr: oidc.ErrIDToken,
		},
		{
			name:    "wrong nonce",
			claims:  func(c jwt.MapClaims, _ *testIdP) { c["nonce"] = "not-the-ceremony-nonce" },
			wantErr: oidc.ErrIDToken,
		},
		{
			name:    "no nonce",
			claims:  func(c jwt.MapClaims, _ *testIdP) { delete(c, "nonce") },
			wantErr: oidc.ErrIDToken,
		},
		{
			name:    "no subject",
			claims:  func(c jwt.MapClaims, _ *testIdP) { delete(c, "sub") },
			wantErr: oidc.ErrIDToken,
		},
		{
			name: "alg none",
			sign: func(c jwt.MapClaims, _ *testIdP) string {
				s, _ := jwt.NewWithClaims(jwt.SigningMethodNone, c).SignedString(jwt.UnsafeAllowNoneSignatureType)
				return s
			},
			wantErr: oidc.ErrIDToken,
		},
		{
			// The classic confusion: HMAC keyed with the RSA public key a
			// verifier would look up for this kid.
			name: "HS256 keyed with the public key",
			sign: func(c jwt.MapClaims, idp *testIdP) string {
				der, _ := x509.MarshalPKIXPublicKey(&idp.key.PublicKey)
				tok := jwt.NewWithClaims(jwt.SigningMethodHS256, c)
				tok.Header["kid"] = idp.kid
				s, _ := tok.SignedString(der)
				return s
			},
			wantErr: oidc.ErrIDToken,
		},
		{
			name: "unknown key id",
			sign: func(c jwt.MapClaims, idp *testIdP) string {
				tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
				tok.Header["kid"] = "nobody"
				s, _ := tok.SignedString(idp.key)
				return s
			},
			wantErr: oidc.ErrIDToken,
		},
		{
			name: "oversized token",
			claims: func(c jwt.MapClaims, _ *testIdP) {
				c["padding"] = strings.Repeat("x", 70<<10)
			},
			wantErr: oidc.ErrIDToken,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			idp := newTestIdP(t)
			if tt.claims != nil {
				idp.claims = func(a authorization) jwt.MapClaims {
					c := idp.defaultClaims(a)
					tt.claims(c, idp)
					return c
				}
			}
			if tt.sign != nil {
				idp.sign = func(c jwt.MapClaims) string { return tt.sign(c, idp) }
			}
			id, err := login(t, newProvider(t, idp), idp)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if id.Issuer != idp.srv.URL || id.Subject != "user-123" {
				t.Errorf("identity = %s / %s", id.Issuer, id.Subject)
			}
			if id.Email != "ops@example.test" || !id.EmailVerified || id.Name != "Ops Person" {
				t.Errorf("profile = %+v", id)
			}
			if !slices.Equal(id.Groups, []string{"seed-admins", "netops"}) {
				t.Errorf("groups = %v", id.Groups)
			}
		})
	}
}

// A nonce is spent with its ceremony: an ID token minted for an earlier
// sign-in is refused when replayed into a later one.
func TestNonceReplayRefused(t *testing.T) {
	t.Parallel()
	idp := newTestIdP(t)
	p := newProvider(t, idp)

	var firstNonce string
	idp.claims = func(a authorization) jwt.MapClaims {
		if firstNonce == "" {
			firstNonce = a.nonce
		}
		c := idp.defaultClaims(a)
		c["nonce"] = firstNonce
		return c
	}
	if _, err := login(t, p, idp); err != nil {
		t.Fatalf("first sign-in: %v", err)
	}
	if _, err := login(t, p, idp); !errors.Is(err, oidc.ErrIDToken) {
		t.Fatalf("replayed nonce: err = %v, want ErrIDToken", err)
	}
}

func TestCeremonyIsOneTimeAndBound(t *testing.T) {
	t.Parallel()

	t.Run("state reused", func(t *testing.T) {
		t.Parallel()
		idp := newTestIdP(t)
		p := newProvider(t, idp)
		c, err := p.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		code, state := idp.authorize(c.AuthURL)
		if _, err := p.Complete(t.Context(), c.State, state, code); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Complete(t.Context(), c.State, state, code); !errors.Is(err, oidc.ErrCeremony) {
			t.Fatalf("err = %v, want ErrCeremony", err)
		}
	})

	t.Run("returned state is not the browser's", func(t *testing.T) {
		t.Parallel()
		idp := newTestIdP(t)
		p := newProvider(t, idp)
		mine, err := p.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		theirs, err := p.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		code, state := idp.authorize(theirs.AuthURL)
		if _, err := p.Complete(t.Context(), mine.State, state, code); !errors.Is(err, oidc.ErrCeremony) {
			t.Fatalf("err = %v, want ErrCeremony", err)
		}
		// The mismatch spent the browser's ceremony too.
		if _, err := p.Complete(t.Context(), mine.State, mine.State, code); !errors.Is(err, oidc.ErrCeremony) {
			t.Fatalf("after mismatch: err = %v, want ErrCeremony", err)
		}
	})

	t.Run("expired", func(t *testing.T) {
		t.Parallel()
		idp := newTestIdP(t)
		p := newProvider(t, idp)
		now := time.Now()
		oidc.SetNow(p, func() time.Time { return now })
		c, err := p.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		code, state := idp.authorize(c.AuthURL)
		now = now.Add(oidc.CeremonyTTL + time.Second)
		if _, err := p.Complete(t.Context(), c.State, state, code); !errors.Is(err, oidc.ErrCeremony) {
			t.Fatalf("err = %v, want ErrCeremony", err)
		}
	})

	t.Run("outstanding ceremonies are bounded", func(t *testing.T) {
		t.Parallel()
		idp := newTestIdP(t)
		p := newProvider(t, idp)
		for range oidc.MaxCeremonies {
			if _, err := p.Begin(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.Begin(t.Context()); !errors.Is(err, oidc.ErrTooManyCeremonies) {
			t.Fatalf("err = %v, want ErrTooManyCeremonies", err)
		}
	})
}

func TestKeyRotation(t *testing.T) {
	t.Parallel()
	idp := newTestIdP(t)
	p := newProvider(t, idp)
	oidc.SetMinKeyRefetch(p, 0)

	if _, err := login(t, p, idp); err != nil {
		t.Fatal(err)
	}
	idp.rotateKey("key-2")
	if _, err := login(t, p, idp); err != nil {
		t.Fatalf("after rotation: %v", err)
	}
	if got := idp.jwksFetch.Load(); got != 2 {
		t.Errorf("JWKS fetched %d times, want 2", got)
	}
}

// An unknown kid may not make every callback refetch the issuer's keys.
func TestUnknownKeyRefetchIsThrottled(t *testing.T) {
	t.Parallel()
	idp := newTestIdP(t)
	p := newProvider(t, idp)
	idp.sign = func(c jwt.MapClaims) string {
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
		tok.Header["kid"] = "nobody"
		s, _ := tok.SignedString(idp.key)
		return s
	}
	for range 3 {
		if _, err := login(t, p, idp); !errors.Is(err, oidc.ErrIDToken) {
			t.Fatalf("err = %v, want ErrIDToken", err)
		}
	}
	if got := idp.jwksFetch.Load(); got != 1 {
		t.Errorf("JWKS fetched %d times, want 1", got)
	}
}

func TestDiscovery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(d map[string]any, url string)
	}{
		{"issuer differs from configured", func(d map[string]any, url string) { d["issuer"] = url + "/other" }},
		{"plaintext token endpoint", func(d map[string]any, _ string) { d["token_endpoint"] = "http://idp.example.test/token" }},
		{"no S256 PKCE", func(d map[string]any, _ string) { d["code_challenge_methods_supported"] = []string{"plain"} }},
		{"no usable signing alg", func(d map[string]any, _ string) { d["id_token_signing_alg_values_supported"] = []string{"HS256"} }},
		{"no jwks_uri", func(d map[string]any, _ string) { delete(d, "jwks_uri") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			idp := newTestIdP(t)
			tt.change(idp.discovery, idp.srv.URL)
			if _, err := newProvider(t, idp).Begin(t.Context()); !errors.Is(err, oidc.ErrDiscovery) {
				t.Fatalf("err = %v, want ErrDiscovery", err)
			}
		})
	}
}

func TestTokenEndpointError(t *testing.T) {
	t.Parallel()
	idp := newTestIdP(t)
	idp.tokenError = "invalid_grant"
	if _, err := login(t, newProvider(t, idp), idp); !errors.Is(err, oidc.ErrExchange) {
		t.Fatalf("err = %v, want ErrExchange", err)
	}
}

// Configuring a provider must not contact it: an install that never signs
// anyone in through it never calls out.
func TestNewMakesNoRequest(t *testing.T) {
	t.Parallel()
	var calls int
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("no network")
	})}
	if _, err := oidc.New(oidc.Config{
		Issuer:      "https://idp.example.test",
		ClientID:    testClientID,
		RedirectURL: "https://seed.example.test/cb",
		HTTPClient:  client,
	}); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("New made %d requests", calls)
	}
}

func TestNewValidatesConfig(t *testing.T) {
	t.Parallel()
	valid := oidc.Config{Issuer: "https://idp.example.test", ClientID: "c", RedirectURL: "https://seed.example.test/cb"}
	tests := []struct {
		name   string
		change func(c *oidc.Config)
	}{
		{"plaintext issuer", func(c *oidc.Config) { c.Issuer = "http://idp.example.test" }},
		{"no issuer", func(c *oidc.Config) { c.Issuer = "" }},
		{"no client id", func(c *oidc.Config) { c.ClientID = "" }},
		{"plaintext redirect", func(c *oidc.Config) { c.RedirectURL = "http://seed.example.test/cb" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := valid
			tt.change(&cfg)
			if _, err := oidc.New(cfg); !errors.Is(err, oidc.ErrConfig) {
				t.Fatalf("err = %v, want ErrConfig", err)
			}
		})
	}
}

func TestClaimShapes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		claims       func(c jwt.MapClaims)
		wantGroups   []string
		wantVerified bool
	}{
		{"single group string", func(c jwt.MapClaims) { c["groups"] = "netops" }, []string{"netops"}, true},
		{"no groups", func(c jwt.MapClaims) { delete(c, "groups") }, nil, true},
		{"email_verified as string", func(c jwt.MapClaims) { c["email_verified"] = "true" }, []string{"seed-admins", "netops"}, true},
		{"email_verified absent", func(c jwt.MapClaims) { delete(c, "email_verified") }, []string{"seed-admins", "netops"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			idp := newTestIdP(t)
			idp.claims = func(a authorization) jwt.MapClaims {
				c := idp.defaultClaims(a)
				tt.claims(c)
				return c
			}
			id, err := login(t, newProvider(t, idp), idp)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(id.Groups, tt.wantGroups) || id.EmailVerified != tt.wantVerified {
				t.Errorf("groups = %v verified = %v", id.Groups, id.EmailVerified)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientSecretPost(t *testing.T) {
	t.Parallel()
	idp := newTestIdP(t)
	idp.discovery["token_endpoint_auth_methods_supported"] = []string{"client_secret_post"}
	if _, err := login(t, newProvider(t, idp), idp); err != nil {
		t.Fatal(err)
	}
}

// A redirect that keeps the method would resend the exchange to its target,
// so the exchange fails without following it.
func TestExchangeRefusesRedirects(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, method := range []string{"client_secret_basic", "client_secret_post"} {
			t.Run(fmt.Sprintf("%d %s", status, method), func(t *testing.T) {
				t.Parallel()
				var followed atomic.Bool
				target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					followed.Store(true)
				}))
				t.Cleanup(target.Close)
				idp := newTestIdP(t)
				redirect := httptest.NewUnstartedServer(http.RedirectHandler(target.URL, status))
				redirect.TLS = idp.srv.TLS.Clone()
				redirect.StartTLS()
				t.Cleanup(redirect.Close)
				idp.discovery["token_endpoint"] = redirect.URL
				idp.discovery["token_endpoint_auth_methods_supported"] = []string{method}

				if _, err := login(t, newProvider(t, idp), idp); !errors.Is(err, oidc.ErrExchange) {
					t.Errorf("err = %v, want ErrExchange", err)
				}
				if followed.Load() {
					t.Error("the exchange followed the redirect")
				}
			})
		}
	}
}

// Errors are logged, so none repeats what an address or a refusal can hold.
func TestErrorsDoNotRepeatWhatCanBeSecret(t *testing.T) {
	t.Parallel()
	const secret = "pwSENTINEL"
	refused := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("proxy http://u:" + secret + "@proxy.example.test refused")
	})
	// failAt answers as the provider does, except for requests to path.
	failAt := func(idp *testIdP, path string, fail http.RoundTripper) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == path {
				return fail.RoundTrip(r)
			}
			return idp.srv.Client().Transport.RoundTrip(r)
		})}
	}
	notFound := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	})
	redirected := roundTripFunc(func(*http.Request) (*http.Response, error) {
		to := http.Header{"Location": {"https://idp.example.test/?key=" + secret}}
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: to, Body: http.NoBody}, nil
	})
	notJSON := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("<html>"))}, nil
	})
	const discovery = "/.well-known/openid-configuration"
	for _, tt := range []struct {
		name   string
		client func(idp *testIdP) *http.Client
		change func(idp *testIdP)
		want   error
		says   string
	}{
		{
			name:   "discovery refused",
			client: func(idp *testIdP) *http.Client { return failAt(idp, discovery, refused) },
			want:   oidc.ErrDiscovery, says: discovery + ": the server's answer could not be read",
		},
		{
			name:   "exchange refused",
			client: func(idp *testIdP) *http.Client { return failAt(idp, "/token", refused) },
			change: func(idp *testIdP) { idp.discovery["token_endpoint"] = idp.srv.URL + "/token?key=" + secret },
			want:   oidc.ErrExchange, says: "the server's answer could not be read",
		},
		{
			name:   "keys refused",
			client: func(idp *testIdP) *http.Client { return failAt(idp, "/jwks", refused) },
			change: func(idp *testIdP) { idp.discovery["jwks_uri"] = idp.srv.URL + "/jwks?key=" + secret },
			want:   oidc.ErrDiscovery, says: "/jwks?key=",
		},
		{
			name:   "keys not found",
			client: func(idp *testIdP) *http.Client { return failAt(idp, "/jwks", notFound) },
			change: func(idp *testIdP) { idp.discovery["jwks_uri"] = idp.srv.URL + "/jwks?key=" + secret },
			want:   oidc.ErrDiscovery, says: "status 404",
		},
		{
			name:   "keys not JSON",
			client: func(idp *testIdP) *http.Client { return failAt(idp, "/jwks", notJSON) },
			change: func(idp *testIdP) { idp.discovery["jwks_uri"] = idp.srv.URL + "/jwks?key=" + secret },
			want:   oidc.ErrDiscovery, says: "invalid character",
		},
		{
			name:   "exchange refused with a known code",
			change: func(idp *testIdP) { idp.tokenError = "invalid_grant" },
			want:   oidc.ErrExchange, says: "status 400: invalid_grant",
		},
		{
			name:   "exchange refused with other text",
			change: func(idp *testIdP) { idp.tokenError = "bad code " + secret },
			want:   oidc.ErrExchange, says: "status 400: no known error code",
		},
		{
			name:   "exchange redirected",
			client: func(idp *testIdP) *http.Client { return failAt(idp, "/token", redirected) },
			want:   oidc.ErrExchange, says: "status 307: the token endpoint redirected",
		},
		{
			name:   "plaintext endpoint",
			change: func(idp *testIdP) { idp.discovery["token_endpoint"] = "http://u:" + secret + "@idp.example.test" },
			want:   oidc.ErrDiscovery, says: "token_endpoint: not an https URL",
		},
		{
			name:   "malformed endpoint",
			change: func(idp *testIdP) { idp.discovery["token_endpoint"] = "https://u:" + secret + "@idp.example.test:x" },
			want:   oidc.ErrDiscovery, says: "token_endpoint: not an https URL",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			idp := newTestIdP(t)
			if tt.change != nil {
				tt.change(idp)
			}
			client := idp.srv.Client()
			if tt.client != nil {
				client = tt.client(idp)
			}
			p, err := oidc.New(oidc.Config{
				Issuer: idp.srv.URL, ClientID: testClientID, ClientSecret: "s3cret",
				RedirectURL: "https://seed.example.test/api/v1/sso/callback", HTTPClient: client,
			})
			if err != nil {
				t.Fatal(err)
			}
			c, err := p.Begin(t.Context())
			if err == nil {
				code, state := idp.authorize(c.AuthURL)
				_, err = p.Complete(t.Context(), c.State, state, code)
			}
			if !errors.Is(err, tt.want) || !strings.Contains(err.Error(), tt.says) {
				t.Fatalf("err = %v, want %v that says %q", err, tt.want, tt.says)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error repeats the secret: %v", err)
			}
		})
	}
}

func TestNewDoesNotRepeatAnAddress(t *testing.T) {
	t.Parallel()
	for _, issuer := range []string{"http://u:pwSENTINEL@idp.example.test", "https://u:pwSENTINEL@idp.example.test:x"} {
		_, err := oidc.New(oidc.Config{Issuer: issuer, ClientID: "c", RedirectURL: "https://seed.example.test/cb"})
		if !errors.Is(err, oidc.ErrConfig) || strings.Contains(err.Error(), "SENTINEL") {
			t.Errorf("err = %v, want ErrConfig without the address", err)
		}
	}
}
