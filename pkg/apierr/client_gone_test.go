// SPDX-License-Identifier: BUSL-1.1

package apierr_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

func TestWriteTellsAClientThatWentAwayFromAFailure(t *testing.T) {
	cancelled := func(ctx context.Context) context.Context {
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		return ctx
	}
	expired := func(ctx context.Context) context.Context {
		ctx, cancel := context.WithDeadline(ctx, time.Unix(0, 0))
		cancel()
		return ctx
	}
	open := func(ctx context.Context) context.Context { return ctx }
	inStore := func(ctx context.Context) error { return fmt.Errorf("list devices: %w", ctx.Err()) }

	tests := []struct {
		name    string
		request func(context.Context) context.Context
		handler func(context.Context) context.Context
		fail    func(context.Context) error
		status  int
		level   string
	}{
		{"the client went away", cancelled, open, inStore, 499, "DEBUG"},
		{"the client went away, and the handler gave the failure a code", cancelled, open, func(ctx context.Context) error {
			return apierr.Wrap(ctx.Err(), apierr.Unavailable, "The store is busy.", "Retry.")
		}, 499, "DEBUG"},
		{"the client went away, and something else failed", cancelled, open, func(context.Context) error {
			return errors.New("disk full")
		}, http.StatusInternalServerError, "ERROR"},
		{"the client went away, and the rollback failed", cancelled, open, func(ctx context.Context) error {
			return fmt.Errorf("save device: %w", errors.Join(ctx.Err(), errors.New("rollback: disk full")))
		}, http.StatusInternalServerError, "ERROR"},
		{"a context of the handler was cancelled", open, cancelled, inStore, http.StatusInternalServerError, "ERROR"},
		{"a deadline of the handler passed", open, expired, inStore, http.StatusInternalServerError, "ERROR"},
		{"the request's deadline passed", expired, open, inStore, http.StatusInternalServerError, "ERROR"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := tc.request(t.Context())
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/devices", nil)
			rec := httptest.NewRecorder()
			var log logged

			apierr.Write(rec, req, log.logger(), tc.fail(tc.handler(ctx)))

			if rec.Code != tc.status {
				t.Errorf("status = %d, want %d", rec.Code, tc.status)
			}
			if got, want := rec.Body.Len() == 0, tc.status == 499; got != want {
				t.Errorf("no body = %v, want %v: %q", got, want, rec.Body.String())
			}
			line := log.line(t)
			if line["level"] != tc.level {
				t.Errorf("level = %v, want %s", line["level"], tc.level)
			}
			if line["error"] == nil || line["request_id"] == nil {
				t.Errorf("the line lost the cause or the request ID: %v", line)
			}
		})
	}
}
