// SPDX-License-Identifier: BUSL-1.1

// Package authlog emits the fleet-wide authentication records, so one SIEM
// rule matches them in any product: event=auth.forbidden for every denial,
// 401 or 403; event=auth.login, auth.logout, auth.step_up, auth.recovery or
// auth.password_changed for a sign-in, sign-out, step-up, password recovery or
// password change that succeeded; and event=auth.factor.enrolled or
// auth.factor.removed, with factor=totp or passkey, when an account gains or
// loses a second factor. Which requests are denied or admitted, and why, is
// the product's decision; this package fixes the event names, the reason and
// factor vocabularies and the attribute keys. A product adds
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
	// EventPasswordChanged: a signed-in caller replaced their password,
	// proved by the current one.
	EventPasswordChanged Event = "auth.password_changed"
)

// Succeeded logs one successful authentication step at info level, with the
// same attribute keys as [Forbidden]. username is optional and omitted from
// the record when empty.
func Succeeded(ctx context.Context, logger *slog.Logger, r *http.Request, event Event, clientIP, username string) {
	logger.LogAttrs(ctx, slog.LevelInfo, "Authentication succeeded", record(r, string(event), clientIP, username)...)
}

// FactorEvent names a change to an account's second factors. It is a type
// of its own so that [FactorChanged], which always records the factor, is the
// only way to log one.
type FactorEvent string

const (
	// EventFactorEnrolled: the account gained a second factor.
	EventFactorEnrolled FactorEvent = "auth.factor.enrolled"
	// EventFactorRemoved: the account lost a second factor, by its holder's
	// choice. Recovery clearing every factor is [EventRecovery].
	EventFactorRemoved FactorEvent = "auth.factor.removed"
)

// Factor is the kind of second factor a [FactorEvent] concerns. Like
// [Reason], the vocabulary is closed.
type Factor string

const (
	// FactorTOTP: an authenticator app's time-based codes (RFC 6238).
	FactorTOTP Factor = "totp"
	// FactorPasskey: a WebAuthn credential.
	FactorPasskey Factor = "passkey"
)

// FactorChanged logs one second-factor change at info level, with the same
// attribute keys as [Succeeded] plus factor. username is optional and omitted
// from the record when empty.
func FactorChanged(
	ctx context.Context, logger *slog.Logger, r *http.Request,
	event FactorEvent, factor Factor, clientIP, username string,
) {
	logger.LogAttrs(ctx, slog.LevelInfo, "Second factor changed",
		record(r, string(event), clientIP, username, slog.String("factor", string(factor)))...)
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
