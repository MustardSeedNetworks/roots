// SPDX-License-Identifier: BUSL-1.1

// Package authlog emits the fleet-wide authentication records, so one SIEM
// rule matches them in any product: event=auth.forbidden for every denial,
// 401 or 403, and event=auth.login, auth.logout, auth.step_up or auth.recovery
// for a sign-in, sign-out, step-up or password recovery that succeeded. Which requests are denied or
// admitted, and why, is the product's decision; this package fixes the event
// names, the reason vocabulary and the attribute keys. A product adds
// attributes of its own through the logger it passes (logger.With).
package authlog

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/MustardSeedNetworks/roots/pkg/logsafe"
)

// Reason says why a request was denied. The vocabulary is closed on purpose:
// a product that needs another reason adds it here so every product shares it.
type Reason string

const (
	// ReasonCredentials: no valid credentials, such as a failed login or a
	// missing, malformed, expired or revoked token. This is the record of a
	// 401: there is no separate unauthenticated event.
	ReasonCredentials Reason = "credentials"
	// ReasonRole: the caller is authenticated but its role is too low.
	ReasonRole Reason = "role"
	// ReasonScope: the caller's token scope is too narrow for the request.
	ReasonScope Reason = "scope"
	// ReasonLocked: a password login refused because repeated failures locked
	// the account. The client is told what it is told for a wrong password;
	// only the audit trail tells the two apart.
	ReasonLocked Reason = "locked"
	// ReasonHost: the Host header names a host the daemon does not serve.
	ReasonHost Reason = "host"
)

// Forbidden logs one denied request at warn level. clientIP is the caller's
// address as the product resolves it (proxy trust is the product's policy).
// username is optional and omitted from the record when empty.
func Forbidden(ctx context.Context, logger *slog.Logger, r *http.Request, reason Reason, clientIP, username string) {
	logger.LogAttrs(ctx, slog.LevelWarn, "Forbidden: request denied",
		record(r, "auth.forbidden", clientIP, username, slog.String("reason", string(reason)))...)
}

// Event names an authentication step that succeeded. Like [Reason], the
// vocabulary is closed so every product logs the same names.
type Event string

const (
	// EventLogin: a sign-in completed, with every factor it needed.
	EventLogin Event = "auth.login"
	// EventLogout: a session was ended by its holder.
	EventLogout Event = "auth.logout"
	// EventStepUp: a signed-in caller re-entered their password to confirm a
	// sensitive action.
	EventStepUp Event = "auth.step_up"
	// EventRecovery: a forgotten password was reset, by a passkey proof or
	// by file-trigger recovery.
	EventRecovery Event = "auth.recovery"
)

// Succeeded logs one successful authentication step at info level, with the
// same attribute keys as [Forbidden]. username is optional and omitted from
// the record when empty.
func Succeeded(ctx context.Context, logger *slog.Logger, r *http.Request, event Event, clientIP, username string) {
	logger.LogAttrs(ctx, slog.LevelInfo, "Authentication succeeded", record(r, string(event), clientIP, username)...)
}

func record(r *http.Request, event, clientIP, username string, extra ...slog.Attr) []slog.Attr {
	attrs := append([]slog.Attr{slog.String("event", event)}, extra...)
	attrs = append(attrs,
		slog.String("client_ip", logsafe.String(clientIP)),
		slog.String("path", logsafe.String(r.URL.Path)),
		slog.String("method", logsafe.String(r.Method)),
	)
	if username != "" {
		attrs = append(attrs, slog.String("username", logsafe.String(username)))
	}
	return attrs
}
