// SPDX-License-Identifier: BUSL-1.1

package authlog_test

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"maps"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/authlog"
)

func TestForbidden(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		reason   authlog.Reason
		username string
		want     string
	}{
		{name: "credentials", reason: authlog.ReasonCredentials, want: "credentials"},
		{name: "role", reason: authlog.ReasonRole, username: "operator", want: "role"},
		{name: "scope", reason: authlog.ReasonScope, want: "scope"},
		{name: "locked", reason: authlog.ReasonLocked, username: "admin", want: "locked"},
		{name: "host", reason: authlog.ReasonHost, want: "host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, nil))
			r := httptest.NewRequestWithContext(t.Context(), "DELETE", "/api/v1/things?x=secret", nil)

			authlog.Forbidden(t.Context(), logger, r, tt.reason, "198.51.100.7", tt.username)

			var rec map[string]any
			if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
				t.Fatalf("record is not JSON: %v", err)
			}
			want := map[string]any{
				"event":     "auth.forbidden",
				"reason":    tt.want,
				"client_ip": "198.51.100.7",
				"path":      "/api/v1/things",
				"method":    "DELETE",
				"level":     "WARN",
			}
			for k, v := range want {
				if rec[k] != v {
					t.Errorf("%s = %v, want %v", k, rec[k], v)
				}
			}
			got, has := rec["username"]
			if tt.username == "" && has {
				t.Errorf("username present for an anonymous denial: %v", got)
			}
			if tt.username != "" && got != tt.username {
				t.Errorf("username = %v, want %v", got, tt.username)
			}
		})
	}
}

func TestForbidden_StripsControlCharactersFromCallerValues(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/ok", nil)
	r.URL.Path = "/a\r\nevent=auth.ok\x1b[2J"

	authlog.Forbidden(t.Context(), logger, r, authlog.ReasonCredentials, "10.0.0.1\nlevel=INFO", "bob\r\nreason=role\x00")

	out := buf.String()
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("record split across lines: %q", out)
	}
	for _, bad := range []string{"\r", "\x1b", "\x00"} {
		if strings.Contains(out, bad) {
			t.Errorf("control character %q survived: %q", bad, out)
		}
	}
	for _, want := range []string{"/aevent=auth.ok", "10.0.0.1level=INFO", "bobreason=role"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestSucceeded(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		event    authlog.Event
		username string
		want     string
	}{
		{name: "login", event: authlog.EventLogin, username: "admin", want: "auth.login"},
		{name: "logout without a known user", event: authlog.EventLogout, want: "auth.logout"},
		{name: "step-up", event: authlog.EventStepUp, username: "admin", want: "auth.step_up"},
		{name: "recovery", event: authlog.EventRecovery, username: "admin", want: "auth.recovery"},
		{name: "password changed", event: authlog.EventPasswordChanged, username: "admin", want: "auth.password_changed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, nil))
			r := httptest.NewRequestWithContext(t.Context(), "POST", "/api/v1/auth/login?next=/x", nil)

			authlog.Succeeded(t.Context(), logger, r, tt.event, "198.51.100.7", tt.username)

			var rec map[string]any
			if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
				t.Fatalf("record is not JSON: %v", err)
			}
			want := map[string]any{
				"event":     tt.want,
				"client_ip": "198.51.100.7",
				"path":      "/api/v1/auth/login",
				"method":    "POST",
				"level":     "INFO",
			}
			for k, v := range want {
				if rec[k] != v {
					t.Errorf("%s = %v, want %v", k, rec[k], v)
				}
			}
			if _, has := rec["reason"]; has {
				t.Errorf("a success record carries a denial reason: %v", rec)
			}
			got, has := rec["username"]
			if tt.username == "" && has {
				t.Errorf("username present though none was given: %v", got)
			}
			if tt.username != "" && got != tt.username {
				t.Errorf("username = %v, want %v", got, tt.username)
			}
		})
	}
}

func TestFactorChanged(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		event     authlog.FactorEvent
		factor    authlog.Factor
		username  string
		wantEvent string
		want      string
	}{
		{"totp enrolled", authlog.EventFactorEnrolled, authlog.FactorTOTP, "admin", "auth.factor.enrolled", "totp"},
		{"passkey enrolled", authlog.EventFactorEnrolled, authlog.FactorPasskey, "admin", "auth.factor.enrolled", "passkey"},
		{"totp removed", authlog.EventFactorRemoved, authlog.FactorTOTP, "admin", "auth.factor.removed", "totp"},
		{"passkey removed, no user", authlog.EventFactorRemoved, authlog.FactorPasskey, "", "auth.factor.removed", "passkey"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, nil))
			r := httptest.NewRequestWithContext(t.Context(), "POST", "/api/v1/auth/totp/confirm?x=1", nil)

			authlog.FactorChanged(t.Context(), logger, r, tt.event, tt.factor, "198.51.100.7", tt.username)

			var rec map[string]any
			if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
				t.Fatalf("record is not JSON: %v", err)
			}
			want := map[string]any{
				"event":     tt.wantEvent,
				"factor":    tt.want,
				"client_ip": "198.51.100.7",
				"path":      "/api/v1/auth/totp/confirm",
				"method":    "POST",
				"level":     "INFO",
			}
			for k, v := range want {
				if rec[k] != v {
					t.Errorf("%s = %v, want %v", k, rec[k], v)
				}
			}
			got, has := rec["username"]
			if tt.username == "" && has {
				t.Errorf("username present though none was given: %v", got)
			}
			if tt.username != "" && got != tt.username {
				t.Errorf("username = %v, want %v", got, tt.username)
			}
		})
	}
}

// TestVocabularyIsClosed pins every value of the closed vocabularies. A SIEM
// rule matches these strings in every product, so adding, renaming or removing
// one is a fleet decision that changes this list on purpose.
func TestVocabularyIsClosed(t *testing.T) {
	t.Parallel()
	want := map[string][]string{
		"Reason":      {"credentials", "host", "locked", "role", "scope"},
		"Event":       {"auth.login", "auth.logout", "auth.password_changed", "auth.recovery", "auth.step_up"},
		"FactorEvent": {"auth.factor.enrolled", "auth.factor.removed"},
		"Factor":      {"passkey", "totp"},
	}

	file, err := parser.ParseFile(token.NewFileSet(), "authlog.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			typ, ok := value.Type.(*ast.Ident)
			if !ok {
				t.Fatalf("constant %s has no named type", value.Names[0])
			}
			for _, v := range value.Values {
				lit, ok := v.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("constant of type %s is not a string literal", typ.Name)
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				got[typ.Name] = append(got[typ.Name], s)
			}
		}
	}
	for _, values := range got {
		slices.Sort(values)
	}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("vocabulary = %v, want %v", got, want)
	}
}
