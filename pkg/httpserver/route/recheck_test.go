// SPDX-License-Identifier: BUSL-1.1

package route_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver/route"
)

// caller is a session store of one: Auth reads it for every check and puts what
// it read on the context, as a product's does.
type caller struct {
	signedIn bool
	role     string
	first    int
	again    int
}

type roleKey struct{}

func (c *caller) check(count *int) route.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*count++
			if r.Context().Value(roleKey{}) != nil {
				panic("the check saw what an earlier check stored")
			}
			if !c.signedIn {
				jsonError(w, r, http.StatusUnauthorized, "unauthenticated", "sign in")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), roleKey{}, c.role)))
		})
	}
}

func (c *caller) config() route.Config {
	return route.Config{
		Error: jsonError, MaxBodyBytes: 16, Logger: slog.New(slog.DiscardHandler),
		Auth: c.check(&c.first), AuthAgain: c.check(&c.again),
		Scope: func(scope string) route.Middleware {
			return func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Context().Value(roleKey{}) != scope {
						jsonError(w, r, http.StatusForbidden, "permission_denied", "not your role")
						return
					}
					next.ServeHTTP(w, r)
				})
			}
		},
	}
}

// body runs onRead before its first byte is read.
type body struct {
	io.Reader

	onRead func()
}

func (b *body) Read(p []byte) (int, error) {
	if b.onRead != nil {
		b.onRead()
		b.onRead = nil
	}
	return b.Reader.Read(p)
}

// TestCallerIsCheckedAgainAfterTheBody covers both ways a route does it: the
// registrar's own and a handler's call to Recheck.
func TestCallerIsCheckedAgainAfterTheBody(t *testing.T) {
	tests := []struct {
		name   string
		onRead func(*caller)
		want   int
	}{
		{"still admitted", func(*caller) {}, http.StatusNoContent},
		{"session ended", func(c *caller) { c.signedIn = false }, http.StatusUnauthorized},
		{"role changed", func(c *caller) { c.role = "viewer" }, http.StatusForbidden},
	}
	for _, self := range []bool{false, true} {
		for _, tt := range tests {
			name := tt.name + ", registrar"
			if self {
				name = tt.name + ", handler"
			}
			t.Run(name, func(t *testing.T) {
				c := &caller{signedIn: true, role: "admin"}
				var wrote string
				g := route.New(c.config())
				g.Register(route.Route{
					Path: "/x", Methods: []string{http.MethodPost}, Auth: true, Scope: "admin", SelfRecheck: self,
					Handler: func(w http.ResponseWriter, r *http.Request) {
						got, err := io.ReadAll(r.Body)
						if err != nil {
							t.Errorf("read the body: %v", err)
						}
						if self && !route.Recheck(w, r) {
							return
						}
						wrote = string(got)
						w.WriteHeader(http.StatusNoContent)
					},
				})
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x",
					&body{Reader: strings.NewReader("payload"), onRead: func() { tt.onRead(c) }})

				rec := serve(g.Handler(), req)

				if rec.Code != tt.want {
					t.Errorf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
				}
				want := ""
				if tt.want == http.StatusNoContent {
					want = "payload"
				}
				if wrote != want {
					t.Errorf("handler wrote %q, want %q", wrote, want)
				}
				if c.first != 1 || c.again != 1 {
					t.Errorf("Auth ran %d times and AuthAgain %d, want once each", c.first, c.again)
				}
			})
		}
	}
}

// TestBodyIsNotReadWithoutASession: a caller who is refused never makes the
// registrar hold a body.
func TestBodyIsNotReadWithoutASession(t *testing.T) {
	g := route.New((&caller{}).config())
	g.Register(route.Route{Path: "/x", Auth: true, Handler: ok(&trace{})})
	read := false
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x",
		&body{Reader: strings.NewReader("payload"), onRead: func() { read = true }})

	if rec := serve(g.Handler(), req); rec.Code != http.StatusUnauthorized || read {
		t.Errorf("status %d, body read %v; want 401 and an unread body", rec.Code, read)
	}
}

// TestDeclaredLengthDoesNotSkipTheCheck: only a request with no body at all is
// checked once.
func TestDeclaredLengthDoesNotSkipTheCheck(t *testing.T) {
	c := &caller{signedIn: true, role: "admin"}
	tr := &trace{}
	g := route.New(c.config())
	g.Register(route.Route{Path: "/x", Auth: true, Handler: ok(tr)})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x",
		&body{Reader: strings.NewReader(""), onRead: func() { c.signedIn = false }})
	req.ContentLength = 0

	if rec := serve(g.Handler(), req); rec.Code != http.StatusUnauthorized || len(tr.get()) != 0 {
		t.Errorf("status %d, handler ran %v; want 401 and no handler", rec.Code, tr.get())
	}
}

// TestHandlerSeesTheRequestItWasSent drives a real server: the handler gets the
// body, its length and the path values as sent, whatever the registrar did.
func TestHandlerSeesTheRequestItWasSent(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		body       io.Reader
		wantBody   string
		wantLength int64
		wantStatus int
		wantAgain  int
	}{
		{"known length", http.MethodPost, strings.NewReader("payload"), "payload", 7, http.StatusOK, 1},
		{"unknown length", http.MethodPut, io.MultiReader(strings.NewReader("payload")), "payload", -1, http.StatusOK, 1},
		{"at the cap", http.MethodPatch, strings.NewReader(strings.Repeat("x", 16)), strings.Repeat("x", 16), 16, http.StatusOK, 1},
		{"over the cap", http.MethodPost, strings.NewReader(strings.Repeat("x", 17)), "", 17, http.StatusRequestEntityTooLarge, 1},
		{"no body", http.MethodPost, nil, "", 0, http.StatusOK, 0},
		{"delete without a body", http.MethodDelete, nil, "", 0, http.StatusOK, 0},
		{"read", http.MethodGet, strings.NewReader("payload"), "payload", 7, http.StatusOK, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &caller{signedIn: true, role: "admin"}
			var gotBody, gotID string
			var gotLength int64
			g := route.New(c.config())
			g.Register(route.Route{Path: "/x/{id}", Auth: true, Scope: "admin", Handler: func(w http.ResponseWriter, r *http.Request) {
				gotID, gotLength = r.PathValue("id"), r.ContentLength
				b, err := io.ReadAll(r.Body)
				if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
					jsonError(w, r, http.StatusRequestEntityTooLarge, "too_large", "too large")
					return
				}
				if err != nil {
					t.Errorf("read the body: %v", err)
				}
				gotBody = string(b)
			}})
			srv := httptest.NewServer(g.Handler())
			t.Cleanup(srv.Close)
			req, err := http.NewRequestWithContext(t.Context(), tt.method, srv.URL+"/x/7", tt.body)
			if err != nil {
				t.Fatal(err)
			}

			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()

			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			if gotBody != tt.wantBody || gotLength != tt.wantLength || gotID != "7" {
				t.Errorf("handler got %q, length %d, id %q; want %q, %d, \"7\"", gotBody, gotLength, gotID, tt.wantBody, tt.wantLength)
			}
			if c.first != 1 || c.again != tt.wantAgain {
				t.Errorf("Auth ran %d times and AuthAgain %d, want 1 and %d", c.first, c.again, tt.wantAgain)
			}
			if tt.wantStatus == http.StatusRequestEntityTooLarge && !resp.Close {
				t.Error("the connection stays open after a body over the cap")
			}
		})
	}
}

// TestLargeBodyRouteDeclaresItsCheck: a state-changing Auth route over
// MaxBufferedBody registers only with SelfRecheck, which its policy shows.
func TestLargeBodyRouteDeclaresItsCheck(t *testing.T) {
	large := route.Route{Path: "/x", Auth: true, MaxBodyBytes: route.MaxBufferedBody + 1, Handler: ok(&trace{})}
	with := func(change func(*route.Route)) route.Route {
		rt := large
		change(&rt)
		return rt
	}
	inherited := (&caller{}).config()
	inherited.MaxBodyBytes = route.MaxBufferedBody + 1
	tests := []struct {
		name  string
		cfg   route.Config
		rt    route.Route
		panic bool
	}{
		{"undeclared", (&caller{}).config(), large, true},
		{"undeclared, cap from the config", inherited, with(func(rt *route.Route) { rt.MaxBodyBytes = 0 }), true},
		{"declared", (&caller{}).config(), with(func(rt *route.Route) { rt.SelfRecheck = true }), false},
		{"at the limit", (&caller{}).config(), with(func(rt *route.Route) { rt.MaxBodyBytes-- }), false},
		{"reads only", (&caller{}).config(), with(func(rt *route.Route) { rt.Methods = []string{http.MethodGet} }), false},
		{"no session needed", (&caller{}).config(), with(func(rt *route.Route) { rt.Auth = false }), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := route.New(tt.cfg)
			defer func() {
				msg, _ := recover().(string)
				if got := strings.Contains(msg, "set SelfRecheck"); got != tt.panic {
					t.Errorf("panic = %q, want one: %v", msg, tt.panic)
				}
				declared := slices.ContainsFunc(g.Policies(), func(p route.Policy) bool { return p.SelfRecheck })
				if declared != tt.rt.SelfRecheck {
					t.Errorf("the manifest shows selfRecheck %v, want %v", declared, tt.rt.SelfRecheck)
				}
			}()
			g.Register(tt.rt)
		})
	}
}

// TestStateChangingAuthRouteNeedsAuthAgain: without the hook a product gets a
// daemon that does not start, not a route that checks once.
func TestStateChangingAuthRouteNeedsAuthAgain(t *testing.T) {
	cfg := (&caller{}).config()
	cfg.AuthAgain = nil
	g := route.New(cfg)
	g.Register(route.Route{Path: "/read", Auth: true, Methods: []string{http.MethodGet}, Handler: ok(&trace{})})
	defer func() {
		if msg, _ := recover().(string); !strings.Contains(msg, "Config.AuthAgain is nil") {
			t.Errorf("panic = %q, want it to name Config.AuthAgain", msg)
		}
	}()
	g.Register(route.Route{Path: "/write", Auth: true, Methods: []string{http.MethodPost}, Handler: ok(&trace{})})
}

func TestRecheckOutsideAnAuthRoutePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Recheck did not panic")
		}
	}()
	route.Recheck(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x", nil))
}
