// SPDX-License-Identifier: BUSL-1.1

package launch

import (
	"context"
	"errors"
	"testing"
)

func TestOpen(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{name: "https", in: "https://localhost:8443", want: "https://localhost:8443"},
		{name: "http with path", in: "http://127.0.0.1:8444/setup", want: "http://127.0.0.1:8444/setup"},
		{name: "ipv6", in: "https://[::1]:8445", want: "https://[::1]:8445"},
		{name: "file scheme", in: "file:///etc/passwd"},
		{name: "custom scheme", in: "ms-settings:privacy"},
		{name: "bare path", in: "/usr/bin/seed"},
		{name: "no host", in: "https:///x"},
		{name: "unparsable", in: "https://[::1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			err := open(t.Context(), tc.in, func(_ context.Context, u string) error {
				got = u
				return nil
			})
			if tc.want == "" {
				if err == nil || got != "" {
					t.Fatalf("open(%q) = %v and opened %q; want a refusal before the opener", tc.in, err, got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("open(%q) = %v, opened %q; want %q", tc.in, err, got, tc.want)
			}
		})
	}
}

func TestOpenReportsOpenerFailure(t *testing.T) {
	boom := errors.New("no browser")
	err := open(t.Context(), "https://localhost:8443", func(context.Context, string) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("open = %v, want it to wrap the opener error", err)
	}
}
