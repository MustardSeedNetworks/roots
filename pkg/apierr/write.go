// SPDX-License-Identifier: BUSL-1.1

package apierr

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"

	"github.com/MustardSeedNetworks/roots/pkg/csrf"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver/route"
)

// The operator-facing text for a failure that is not an *Error. It says only
// that the fault is the product's, never the raw error, which names paths,
// addresses and internals that are the log's business.
const (
	internalMessage = "The action failed on an internal fault."
	internalHint    = "Retry once. If it fails again, report it with the request ID; the service log has the cause under request_id="
)

// statusClientGone answers a request that its client gave up: nobody reads it, but
// with no status net/http would send 200 and the request log would show a success.
const statusClientGone = 499

// Body is the JSON a failed request returns. Field names are the fleet wire
// contract (ADR-0006); the TypeScript side is roots ui's toApiError.
type Body struct {
	Code       Code     `json:"code"`
	Message    string   `json:"message"`
	Hint       string   `json:"hint,omitempty"`
	Field      string   `json:"field,omitempty"`
	RequestID  string   `json:"requestId"`
	RetryAfter int      `json:"retryAfter,omitempty"`
	Details    []Detail `json:"details,omitempty"`
	Text       *Text    `json:"text,omitempty"`
}

// Resolver logs and answers failures for one product. Scrub, when set,
// rewrites every cause before it is logged: a cause can quote configuration
// values (an SNMP community, a token). pkg/redact Cause removes credential
// shapes; a product that knows its secret values composes it with Values.
// The package-level [Resolve], [Write] and [ErrorFunc] are a Resolver with no
// scrubber.
type Resolver struct {
	Logger *slog.Logger
	Scrub  func(string) string
}

// Resolve turns any error into the *Error an operator is shown, logging the
// underlying cause with the request ID. An error that is not an *Error is an
// internal fault: it is logged in full and replaced by a generic message, so
// the raw text never reaches a client.
//
// It is the one place a failure is logged, so a handler that returns through
// [Write] or a Connect interceptor that calls Resolve never needs its own log
// line, and never loses the cause by forgetting one.
//
// A request that its client gave up is no fault: when ctx, the request's own
// context, was cancelled and err is [context.Canceled], the line is a debug one.
func Resolve(ctx context.Context, logger *slog.Logger, err error) (*Error, string) {
	return Resolver{Logger: logger}.Resolve(ctx, err)
}

// Resolve is [Resolve] with r's scrubber applied to the logged cause.
func (r Resolver) Resolve(ctx context.Context, err error) (*Error, string) {
	id := requestID(ctx)
	return r.resolve(ctx, id, err), id
}

// resolve is Resolve under an id that is already chosen.
func (r Resolver) resolve(ctx context.Context, id string, err error) *Error {
	logger := r.Logger
	e, ok := As(err)
	if !ok || !e.Code.Valid() {
		code := Internal
		if ok {
			code = e.Code
		}
		level := slog.LevelError
		if clientGone(ctx, err) {
			level = slog.LevelDebug
		}
		logger.Log(ctx, level, "action failed",
			"code", string(Internal),
			"invalid_code", string(code),
			"request_id", id,
			"error", r.scrubbed(err),
		)
		return &Error{Code: Internal, Message: internalMessage, Hint: internalHint + id, Text: internalText(id), cause: err}
	}
	level := slog.LevelWarn
	if e.Code.HTTPStatus() >= http.StatusInternalServerError {
		level = slog.LevelError
	}
	if clientGone(ctx, err) {
		level = slog.LevelDebug
	}
	attrs := []any{
		"code", string(e.Code),
		"message", e.Message,
		"request_id", id,
	}
	if e.Field != "" {
		attrs = append(attrs, "field", e.Field)
	}
	if e.Text != nil {
		// The code only: a value can come from another device.
		attrs = append(attrs, "text_code", e.Text.Code, "text_sent", e.Text.wire() != nil)
	}
	if e.cause != nil {
		attrs = append(attrs, "error", r.scrubbed(e.cause))
	}
	logger.Log(ctx, level, "action failed", attrs...)
	return e
}

// clientGone reports whether err only says that the client gave up the request
// whose context is ctx. A deadline, or a context of the handler's own that was
// cancelled, is a failure like any other. So is a cancellation joined with another
// error, such as a rollback that failed: [errors.Unwrap] stops at a join.
func clientGone(ctx context.Context, err error) bool {
	if !errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	last := err
	for next := errors.Unwrap(last); next != nil; next = errors.Unwrap(last) {
		last = next
	}
	// The value itself: errors.Is would look into the join.
	return any(last) == any(context.Canceled)
}

// scrubbed is what the log may say about err: its text through r.Scrub, or
// err itself when there is no scrubber.
func (r Resolver) scrubbed(err error) any {
	if r.Scrub == nil {
		return err
	}
	return r.Scrub(err.Error())
}

// Write logs err's cause and writes the JSON error body with the status its
// code maps to. It sets Retry-After when the error advises a retry delay. A request
// that its client gave up gets status 499 and no body.
func Write(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	Resolver{Logger: logger}.Write(w, r, err)
}

// Write is [Write] with r's scrubber applied to the logged cause.
func (r Resolver) Write(w http.ResponseWriter, req *http.Request, err error) {
	e, id := r.Resolve(req.Context(), err)
	if clientGone(req.Context(), err) {
		w.WriteHeader(statusClientGone)
		return
	}
	writeBody(w, e, id, e.Code.HTTPStatus())
}

func writeBody(w http.ResponseWriter, e *Error, id string, status int) {
	body := e.body(id)
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	if h.Get(route.RequestIDHeader) == "" {
		h.Set(route.RequestIDHeader, id)
	}
	if body.RetryAfter > 0 {
		h.Set("Retry-After", strconv.Itoa(body.RetryAfter))
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// WriteJSON writes v as a JSON success body with status. The encoding is
// buffered, so a value that cannot be encoded (a NaN, a channel, a failing
// MarshalJSON) is answered as an internal fault in the fleet shape, logged with
// the request ID, instead of a half-written body or a plain-text 500.
func WriteJSON(w http.ResponseWriter, r *http.Request, logger *slog.Logger, status int, v any) {
	Resolver{Logger: logger}.WriteJSON(w, r, status, v)
}

// WriteJSON is [WriteJSON] with r's scrubber applied to the logged cause.
func (r Resolver) WriteJSON(w http.ResponseWriter, req *http.Request, status int, v any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		r.Write(w, req, fmt.Errorf("encode response body: %w", err))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write(buf.Bytes()); err != nil {
		// The status is out, so the client cannot be told; it has usually
		// gone away.
		r.Logger.DebugContext(req.Context(), "response write failed",
			"request_id", route.RequestID(req.Context()), "error", err)
	}
}

// ErrorFunc adapts [Write] to the registrar and CSRF envelope hook
// (route.ErrorFunc / csrf.ErrorFunc), so method-gate, panic and CSRF responses
// use the same shape as handler errors. The status the middleware chose is
// written unchanged (a 405 stays a 405, with its Allow header); the body's code
// is the closed-set member for that status, and the middleware's own code
// string is kept in the log and chooses the hint and the [Text] when it names a
// refusal this package knows (a CSRF refusal is a 403, but its next step is a
// fresh token, not another account). A refused CSRF token also names [csrf.HeaderName] in
// Field, and no other middleware refusal has a Field, so a page can tell a
// stale token from "you may not do this".
func ErrorFunc(logger *slog.Logger) func(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	return Resolver{Logger: logger}.ErrorFunc()
}

// ErrorFunc is [ErrorFunc] with r's scrubber applied to the logged cause.
func (res Resolver) ErrorFunc() func(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	return func(w http.ResponseWriter, r *http.Request, status int, code, message string) {
		e := &Error{Code: codeForStatus(status), Message: message, Hint: middlewareHint(status, code)}
		if refusedCSRFToken(code) {
			e.Field = csrf.HeaderName
		}
		if code != "" {
			e.cause = middlewareCode(code)
		}
		id := requestID(r.Context())
		e.Text = middlewareText(code, id)
		if e.Code == Internal {
			e.Hint = internalHint + id
		}
		writeBody(w, res.resolve(r.Context(), id, e), id, status)
	}
}

type middlewareCode string

func (c middlewareCode) Error() string { return "middleware code " + string(c) }

func codeForStatus(status int) Code {
	switch status {
	case http.StatusBadRequest, http.StatusMethodNotAllowed, http.StatusUnsupportedMediaType, http.StatusRequestEntityTooLarge:
		return InvalidInput
	case http.StatusUnauthorized:
		return Unauthenticated
	case http.StatusForbidden:
		return PermissionDenied
	case http.StatusNotFound:
		return NotFound
	case http.StatusConflict:
		return Conflict
	case http.StatusPreconditionFailed, http.StatusUnprocessableEntity:
		return Precondition
	case http.StatusTooManyRequests:
		return RateLimited
	case http.StatusBadGateway, http.StatusGatewayTimeout:
		return Unreachable
	case http.StatusServiceUnavailable:
		return Unavailable
	}
	if status >= http.StatusBadRequest && status < http.StatusInternalServerError {
		return InvalidInput
	}
	return Internal
}

// csrfHint is the next step for a refused CSRF token. A browser recovers by
// reloading; a script must fetch a token for its session and send it.
const csrfHint = "Reload the page so it fetches a fresh security token, then retry. A script must fetch a new token for its session and send it in the `X-CSRF-Token` header."

// corsHint is the next step for a page whose origin CORS refused.
const corsHint = "Open the interface at the daemon's own address, or ask the administrator to allow this page's origin."

// middlewareHint is the next step for a middleware refusal: chosen by the
// middleware's code when this package knows it, otherwise by the status.
func middlewareHint(status int, code string) string {
	switch {
	case refusedCSRFToken(code):
		return csrfHint
	case code == route.CodeCORSRefused:
		return corsHint
	}
	return hintForStatus(status)
}

// refusedCSRFToken leaves out csrf.CodeUnavailable, which a fresh token cannot fix.
func refusedCSRFToken(code string) bool {
	return code == csrf.CodeMissing || code == csrf.CodeExpired || code == csrf.CodeInvalid
}

func hintForStatus(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "Sign in again, then retry."
	case http.StatusForbidden:
		return "Sign in with an account whose role allows this action."
	case http.StatusMethodNotAllowed:
		return "Update the client: it called this endpoint with a method it does not accept."
	case http.StatusTooManyRequests:
		return "Wait, then retry."
	}
	return ""
}

// body is the wire form. RetryAfter is rounded up to whole seconds so a
// sub-second advice is not sent as "retry now".
func (e *Error) body(id string) Body {
	b := Body{
		Code: e.Code, Message: e.Message, Hint: e.Hint, Field: e.Field, RequestID: id,
		Details: boundedDetails(e.Details), Text: e.Text.wire(),
	}
	if e.RetryAfter > 0 {
		b.RetryAfter = int(math.Ceil(e.RetryAfter.Seconds()))
	}
	return b
}

// ConnectMetaKey is the Connect error-metadata header carrying the fields a
// Connect error has no slot for (code, hint, field, request ID, retry advice,
// details, text).
const ConnectMetaKey = "Msn-Error"

// ConnectMeta returns the [ConnectMetaKey] value for e: the JSON [Body]
// without the message (the Connect error's own message carries it),
// percent-encoded so any text survives as a header value. A browser decodes
// it with JSON.parse(decodeURIComponent(value)).
//
// Trellis wraps a resolved error as:
//
//	e, id := apierr.Resolve(ctx, logger, err)
//	ce := connect.NewError(connect.Code(e.Code.ConnectCode()), errors.New(e.Message))
//	ce.Meta().Set(apierr.ConnectMetaKey, e.ConnectMeta(id))
func (e *Error) ConnectMeta(requestID string) string {
	b := e.body(requestID)
	raw, _ := json.Marshal(struct {
		Code       Code     `json:"code"`
		Hint       string   `json:"hint,omitempty"`
		Field      string   `json:"field,omitempty"`
		RequestID  string   `json:"requestId"`
		RetryAfter int      `json:"retryAfter,omitempty"`
		Details    []Detail `json:"details,omitempty"`
		Text       *Text    `json:"text,omitempty"`
	}{b.Code, b.Hint, b.Field, b.RequestID, b.RetryAfter, b.Details, b.Text})
	return url.PathEscape(string(raw))
}

// requestID is the registrar's ID for the request, or a fresh one when the
// request did not come through the registrar (a Connect handler mounted
// elsewhere), so the operator always has an ID to quote.
func requestID(ctx context.Context) string {
	if id := route.RequestID(ctx); id != "" {
		return id
	}
	return rand.Text()
}
