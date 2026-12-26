// SPDX-License-Identifier: BUSL-1.1

package apierr_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/csrf"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver/route"
)

func TestCodeMapping(t *testing.T) {
	tests := []struct {
		code    apierr.Code
		status  int
		connect uint32
	}{
		{apierr.InvalidInput, 400, 3},
		{apierr.ConfigInvalid, 400, 3},
		{apierr.Unauthenticated, 401, 16},
		{apierr.PermissionDenied, 403, 7},
		{apierr.InterfaceNotApproved, 403, 7},
		{apierr.NotFound, 404, 5},
		{apierr.InterfaceNotFound, 404, 5},
		{apierr.Conflict, 409, 6},
		{apierr.SessionConflict, 409, 6},
		{apierr.AddressConflict, 409, 6},
		{apierr.Precondition, 422, 9},
		{apierr.InterfaceDown, 422, 9},
		{apierr.RateLimited, 429, 8},
		{apierr.Internal, 500, 13},
		{apierr.Unreachable, 502, 14},
		{apierr.Unavailable, 503, 14},
		{apierr.Code("made_up"), 500, 13},
	}
	for _, tc := range tests {
		t.Run(string(tc.code), func(t *testing.T) {
			if got := tc.code.HTTPStatus(); got != tc.status {
				t.Errorf("HTTPStatus = %d, want %d", got, tc.status)
			}
			if got := tc.code.ConnectCode(); got != tc.connect {
				t.Errorf("ConnectCode = %d, want %d", got, tc.connect)
			}
			if tc.code.Valid() != (tc.code != "made_up") {
				t.Errorf("Valid = %v", tc.code.Valid())
			}
		})
	}
}

// Only a true internal fault is a 500; everything an operator can fix is not.
func TestOnlyInternalIs500(t *testing.T) {
	for _, c := range []apierr.Code{
		apierr.InvalidInput, apierr.ConfigInvalid, apierr.Unauthenticated, apierr.PermissionDenied,
		apierr.InterfaceNotApproved, apierr.NotFound, apierr.InterfaceNotFound, apierr.Conflict,
		apierr.SessionConflict, apierr.AddressConflict, apierr.Precondition, apierr.InterfaceDown,
		apierr.RateLimited, apierr.Unreachable, apierr.Unavailable,
	} {
		if c.HTTPStatus() == http.StatusInternalServerError {
			t.Errorf("%s maps to 500", c)
		}
	}
}

func TestErrorText(t *testing.T) {
	cause := errors.New("open /x: permission denied")
	e := apierr.Wrap(cause, apierr.PermissionDenied, "Cannot read /x.", "Run `chmod 600 /x`.")
	if got, want := e.Error(), "Cannot read /x.\nNext step: Run `chmod 600 /x`."; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(e, cause) {
		t.Error("cause not reachable through Unwrap")
	}
	if apierr.New(apierr.NotFound, "Gone.", "").Error() != "Gone." {
		t.Error("hintless Error() should be the message alone")
	}
	wrapped := errors.Join(errors.New("outer"), e)
	if got, ok := apierr.As(wrapped); !ok || got != e {
		t.Error("As did not find the *Error in the chain")
	}
	if f := e.WithField("path"); f.Field != "path" || e.Field != "" {
		t.Error("WithField must copy")
	}
	if !errors.Is(apierr.New(apierr.Internal, "m", "h").WithCause(cause), cause) {
		t.Error("WithCause lost the cause")
	}
}

type logged struct {
	buf bytes.Buffer
}

func (l *logged) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(&l.buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func (l *logged) line(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(l.buf.Bytes(), &m); err != nil {
		t.Fatalf("log is not one JSON line: %q", l.buf.String())
	}
	return m
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) apierr.Body {
	t.Helper()
	var b apierr.Body
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("body is not JSON: %q", rec.Body.String())
	}
	return b
}

func TestWrite(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		status     int
		code       apierr.Code
		message    string
		hint       string
		level      string
		logsCause  string
		retryAfter string
	}{
		{
			name:      "operator error is a 4xx with its own text and a warn line holding the cause",
			err:       apierr.Wrap(errors.New("lookup feth0: no such network interface"), apierr.InterfaceNotFound, "Interface feth0 does not exist.", "List interfaces with `ip -br link`.").WithField("interface"),
			status:    404,
			code:      apierr.InterfaceNotFound,
			message:   "Interface feth0 does not exist.",
			hint:      "List interfaces with `ip -br link`.",
			level:     "WARN",
			logsCause: "no such network interface",
		},
		{
			name:      "a plain error is an internal fault: generic text out, full cause in the log",
			err:       errors.New("pq: relation \"secrets\" does not exist at /var/lib/x"),
			status:    500,
			code:      apierr.Internal,
			message:   "The action failed on an internal fault.",
			level:     "ERROR",
			logsCause: "relation",
		},
		{
			name:       "rate limit carries Retry-After rounded up",
			err:        apierr.New(apierr.RateLimited, "Too many sign-in attempts.", "Wait, then retry.").WithRetryAfter(1500 * time.Millisecond),
			status:     429,
			code:       apierr.RateLimited,
			message:    "Too many sign-in attempts.",
			hint:       "Wait, then retry.",
			level:      "WARN",
			retryAfter: "2",
		},
		{
			name:    "a code outside the set is treated as internal",
			err:     apierr.New(apierr.Code("oops"), "leaky text", ""),
			status:  500,
			code:    apierr.Internal,
			message: "The action failed on an internal fault.",
			level:   "ERROR",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var l logged
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/x", nil)
			apierr.Write(rec, req, l.logger(), tc.err)

			if rec.Code != tc.status {
				t.Errorf("status = %d, want %d", rec.Code, tc.status)
			}
			b := decode(t, rec)
			if b.Code != tc.code || b.Message != tc.message {
				t.Errorf("body = %+v", b)
			}
			if tc.hint != "" && b.Hint != tc.hint {
				t.Errorf("hint = %q, want %q", b.Hint, tc.hint)
			}
			if tc.code == apierr.Internal && !strings.Contains(b.Hint, b.RequestID) {
				t.Errorf("internal hint must quote the request id: %q", b.Hint)
			}
			if b.RequestID == "" || rec.Header().Get("X-Request-ID") != b.RequestID {
				t.Errorf("request id body %q header %q", b.RequestID, rec.Header().Get("X-Request-ID"))
			}
			if got := rec.Header().Get("Retry-After"); got != tc.retryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tc.retryAfter)
			}
			if strings.Contains(rec.Body.String(), "relation") || strings.Contains(rec.Body.String(), "leaky") {
				t.Errorf("internal detail leaked to the client: %s", rec.Body.String())
			}

			line := l.line(t)
			if line["level"] != tc.level {
				t.Errorf("log level = %v, want %s", line["level"], tc.level)
			}
			if line["request_id"] != b.RequestID {
				t.Errorf("log request_id = %v, want %s", line["request_id"], b.RequestID)
			}
			if tc.logsCause != "" && !strings.Contains(l.buf.String(), tc.logsCause) {
				t.Errorf("cause %q not logged: %s", tc.logsCause, l.buf.String())
			}
		})
	}
}

func TestErrorFunc(t *testing.T) {
	tests := []struct {
		status int
		code   apierr.Code
	}{
		{http.StatusForbidden, apierr.PermissionDenied},
		{http.StatusMethodNotAllowed, apierr.InvalidInput},
		{http.StatusUnauthorized, apierr.Unauthenticated},
		{http.StatusTooManyRequests, apierr.RateLimited},
		{http.StatusInternalServerError, apierr.Internal},
		{http.StatusServiceUnavailable, apierr.Unavailable},
		{http.StatusGatewayTimeout, apierr.Unreachable},
		{http.StatusTeapot, apierr.InvalidInput},
		{http.StatusRequestEntityTooLarge, apierr.InvalidInput},
		{http.StatusPreconditionFailed, apierr.Precondition},
	}
	for _, tc := range tests {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			var l logged
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			apierr.ErrorFunc(l.logger())(rec, req, tc.status, "product_code", "The request was refused.")
			if rec.Code != tc.status {
				t.Errorf("status = %d, want the middleware's %d unchanged", rec.Code, tc.status)
			}
			if b := decode(t, rec); b.Code != tc.code {
				t.Errorf("code = %s, want %s", b.Code, tc.code)
			}
			if !strings.Contains(l.buf.String(), "product_code") {
				t.Errorf("middleware code not logged: %s", l.buf.String())
			}
		})
	}
}

// The hint follows the refusal the middleware names, not just its status: a
// CSRF 403 needs a fresh token, a role 403 needs another account. Only a refused
// token names the header: a page sends a request again on that field alone.
func TestErrorFuncHint(t *testing.T) {
	const reload = "Reload the page so it fetches a fresh security token"
	tests := []struct {
		name     string
		status   int
		code     string
		wantCode apierr.Code
		hint     string
	}{
		{"csrf token missing", http.StatusForbidden, csrf.CodeMissing, apierr.PermissionDenied, reload},
		{"csrf token expired", http.StatusForbidden, csrf.CodeExpired, apierr.PermissionDenied, reload},
		{"csrf token invalid", http.StatusForbidden, csrf.CodeInvalid, apierr.PermissionDenied, reload},
		{"csrf unavailable is an internal fault", http.StatusInternalServerError, csrf.CodeUnavailable, apierr.Internal, "under request_id="},
		{"registrar method gate", http.StatusMethodNotAllowed, "method_not_allowed", apierr.InvalidInput, "Update the client"},
		{"registrar panic", http.StatusInternalServerError, "internal_server_error", apierr.Internal, "under request_id="},
		{"unknown 403 code falls back to the role hint", http.StatusForbidden, "insufficient_role", apierr.PermissionDenied, "whose role allows this action"},
		{"cross-origin refusal", http.StatusForbidden, route.CodeCORSRefused, apierr.PermissionDenied, "daemon's own address"},
		{"no code falls back to the status hint", http.StatusUnauthorized, "", apierr.Unauthenticated, "Sign in again"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var l logged
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			apierr.ErrorFunc(l.logger())(rec, req, tc.status, tc.code, "The request was refused.")
			if rec.Code != tc.status {
				t.Errorf("status = %d, want %d unchanged", rec.Code, tc.status)
			}
			b := decode(t, rec)
			if b.Code != tc.wantCode {
				t.Errorf("code = %s, want %s", b.Code, tc.wantCode)
			}
			if !strings.Contains(b.Hint, tc.hint) {
				t.Errorf("hint = %q, want it to contain %q", b.Hint, tc.hint)
			}
			field := ""
			if tc.hint == reload {
				field = csrf.HeaderName
			}
			if b.Field != field {
				t.Errorf("field = %q, want %q", b.Field, field)
			}
			if tc.code == csrf.CodeInvalid && strings.Contains(b.Hint, "role") {
				t.Errorf("CSRF refusal carries the role hint: %q", b.Hint)
			}
			if tc.wantCode == apierr.Internal && !strings.Contains(b.Hint, b.RequestID) {
				t.Errorf("internal hint must quote the request id %q: %q", b.RequestID, b.Hint)
			}
		})
	}
}

func TestConnectMeta(t *testing.T) {
	e := apierr.New(apierr.Unavailable, "Busy.", "Retry in a moment; 100% safe & \"quoted\"\nline").
		WithField("survey_id").WithRetryAfter(30 * time.Second)
	raw := e.ConnectMeta("REQ1")
	if strings.ContainsAny(raw, "\n\r\" ") {
		t.Fatalf("header value not encoded: %q", raw)
	}
	plain, err := url.PathUnescape(raw)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(plain), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"code": "unavailable", "hint": e.Hint, "field": "survey_id", "requestId": "REQ1", "retryAfter": float64(30),
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if _, ok := got["message"]; ok {
		t.Error("message belongs in the Connect error, not the metadata")
	}
}

func TestWriteJSON(t *testing.T) {
	t.Run("success writes the body with the status", func(t *testing.T) {
		var l logged
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/x", nil)
		apierr.WriteJSON(rec, req, l.logger(), http.StatusCreated, map[string]int{"id": 7})
		if rec.Code != http.StatusCreated {
			t.Errorf("status = %d, want 201", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
			t.Errorf("Content-Type = %q", ct)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != `{"id":7}` {
			t.Errorf("body = %q", got)
		}
		if l.buf.Len() != 0 {
			t.Errorf("success logged: %s", l.buf.String())
		}
	})

	t.Run("an encode failure is an internal fault in the fleet shape", func(t *testing.T) {
		var l logged
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/x", nil)
		apierr.WriteJSON(rec, req, l.logger(), http.StatusOK, map[string]float64{"ratio": math.NaN()})
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
		b := decode(t, rec)
		if b.Code != apierr.Internal || !strings.Contains(b.Hint, b.RequestID) {
			t.Errorf("body = %+v", b)
		}
		if b.RequestID == "" || rec.Header().Get("X-Request-ID") != b.RequestID {
			t.Errorf("request id body %q header %q", b.RequestID, rec.Header().Get("X-Request-ID"))
		}
		if strings.Contains(rec.Body.String(), "NaN") || strings.Contains(rec.Body.String(), "ratio") {
			t.Errorf("partial or raw body leaked: %s", rec.Body.String())
		}
		line := l.line(t)
		if line["request_id"] != b.RequestID || line["level"] != "ERROR" {
			t.Errorf("log line = %v, want ERROR with request_id %s", line, b.RequestID)
		}
		if !strings.Contains(l.buf.String(), "encode response body") {
			t.Errorf("cause not logged: %s", l.buf.String())
		}
	})
}
