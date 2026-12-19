// SPDX-License-Identifier: BUSL-1.1

package ifpolicy

import (
	"context"
	"errors"
	"testing"
)

func TestStoreSend(t *testing.T) {
	t.Parallel()
	errDial := errors.New("dial: connection reset")
	tests := []struct {
		name    string
		send    func(context.Context, Request[string]) (Reply, error)
		want    Outcome
		wantErr error
		refused bool
	}{
		{name: "no helper", wantErr: ErrNeedsOperator},
		{
			name:    "helper not listening",
			send:    func(context.Context, Request[string]) (Reply, error) { return Reply{}, ErrUnavailable },
			wantErr: ErrNeedsOperator,
		},
		{
			name:    "transport failure",
			send:    func(context.Context, Request[string]) (Reply, error) { return Reply{}, errDial },
			wantErr: errDial,
		},
		{
			name: "refused",
			send: func(context.Context, Request[string]) (Reply, error) {
				return Reply{Verdict: VerdictRefused, Message: "no such interface"}, nil
			},
			refused: true,
		},
		{
			name: "recorded",
			send: func(context.Context, Request[string]) (Reply, error) { return Reply{Verdict: VerdictAdded}, nil },
			want: Added,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := Store[string]{File: File[string]{Path: "/nonexistent/policy", Trust: OperatorTrust(), Codec: Names{}}, send: tt.send}
			if s.Writable() {
				t.Skip("running as the file's operator: Approve writes the file directly")
			}
			got, err := s.Approve(t.Context(), "eth0")
			var refusal *RefusedError
			switch {
			case tt.refused:
				if !errors.As(err, &refusal) || refusal.Reply.Message != "no such interface" {
					t.Fatalf("Approve = %v; want the helper's refusal", err)
				}
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Approve = %v; want %v", err, tt.wantErr)
				}
			case err != nil || got != tt.want:
				t.Fatalf("Approve = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
