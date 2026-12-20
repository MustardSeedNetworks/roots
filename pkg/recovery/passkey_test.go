// SPDX-License-Identifier: BUSL-1.1

package recovery

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const browser = "browser-cookie-value-at-least-32-bytes"

func TestGrantsRedeem(t *testing.T) {
	t.Parallel()
	errRejected := errors.New("password rejected")
	tests := []struct {
		name    string
		browser string
		token   func(issued string) string
		apply   error
		wantErr error
		reuse   bool // the grant still works afterwards
	}{
		{name: "spent once", browser: browser, token: same, wantErr: nil, reuse: false},
		{name: "rejected password keeps it", browser: browser, token: same, apply: errRejected, wantErr: errRejected, reuse: true},
		{name: "other browser", browser: browser + "x", token: same, wantErr: ErrNoGrant, reuse: true},
		{name: "unknown grant", browser: browser, token: func(string) string { return "nope" }, wantErr: ErrNoGrant, reuse: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			grants := NewGrants()
			issued, err := grants.Issue("acct-1", browser)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			err = grants.Redeem(context.Background(), tt.token(issued.Grant), tt.browser, func(_ context.Context, account string) error {
				got = account
				return tt.apply
			})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Redeem() = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && got != "acct-1" {
				t.Fatalf("apply got account %q", got)
			}
			err = grants.Redeem(context.Background(), issued.Grant, browser, func(context.Context, string) error { return nil })
			if (err == nil) != tt.reuse {
				t.Fatalf("second Redeem() = %v, reuse want %v", err, tt.reuse)
			}
		})
	}
}

func same(s string) string { return s }

func TestGrantsExpire(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		grants := NewGrants()
		issued, err := grants.Issue("acct-1", browser)
		if err != nil {
			t.Fatal(err)
		}
		if want := time.Now().Add(GrantTTL).UTC(); !issued.ExpiresAt.Equal(want) {
			t.Fatalf("ExpiresAt = %v, want %v", issued.ExpiresAt, want)
		}
		time.Sleep(GrantTTL)
		err = grants.Redeem(context.Background(), issued.Grant, browser, func(context.Context, string) error {
			t.Fatal("apply ran on an expired grant")
			return nil
		})
		if !errors.Is(err, ErrNoGrant) {
			t.Fatalf("Redeem() = %v, want ErrNoGrant", err)
		}
	})
}

func TestGrantsSingleUseUnderConcurrency(t *testing.T) {
	t.Parallel()
	grants := NewGrants()
	issued, err := grants.Issue("acct-1", browser)
	if err != nil {
		t.Fatal(err)
	}
	var applied atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			_ = grants.Redeem(context.Background(), issued.Grant, browser, func(context.Context, string) error {
				applied.Add(1)
				return nil
			})
		})
	}
	wg.Wait()
	if n := applied.Load(); n != 1 {
		t.Fatalf("apply ran %d times, want 1", n)
	}
}

func TestGrantsIssueBoundsAndClear(t *testing.T) {
	t.Parallel()
	grants := NewGrants()
	if _, err := grants.Issue("", browser); !errors.Is(err, ErrNoGrant) {
		t.Fatalf("Issue without account = %v", err)
	}
	var first PasskeyGrant
	for i := range maxGrants {
		g, err := grants.Issue("acct", browser)
		if err != nil {
			t.Fatalf("Issue %d: %v", i, err)
		}
		if i == 0 {
			first = g
		}
	}
	if _, err := grants.Issue("acct", browser); !errors.Is(err, ErrGrantCapacity) {
		t.Fatalf("Issue past the bound = %v", err)
	}
	grants.Clear()
	if err := grants.Redeem(context.Background(), first.Grant, browser, func(context.Context, string) error { return nil }); !errors.Is(err, ErrNoGrant) {
		t.Fatalf("Redeem after Clear = %v", err)
	}
}
