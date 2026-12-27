// SPDX-License-Identifier: BUSL-1.1

package apierrtest_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/apierr/apierrtest"
)

type counted struct {
	testing.TB

	failed []string
}

func (*counted) Helper() {}

func (c *counted) Errorf(format string, args ...any) {
	c.failed = append(c.failed, fmt.Sprintf(format, args...))
}

func TestTextsAreSent(t *testing.T) {
	tooMany := apierr.Values{}
	for i := range apierr.MaxValues + 1 {
		tooMany[fmt.Sprintf("v%d", i)] = i
	}
	plain := apierr.New(apierr.InvalidInput, "Refused.", "")
	good := &apierr.Text{Code: "c", Values: apierr.Values{"max": 3}}
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"no texts", plain.WithDetails(apierr.Detail{Reason: "r"}), 0},
		{"good texts, wrapped", fmt.Errorf("save: %w", plain.WithText("c", nil).WithDetails(apierr.Detail{Reason: "r", Text: good})), 0},
		{"no code", plain.WithText("", nil), 1},
		{"too many values, twice", plain.WithText("c", tooMany).
			WithDetails(apierr.Detail{Reason: "r", Text: &apierr.Text{Code: "c", Values: tooMany}}), 2},
		{"a raw error in a finding", plain.
			WithDetails(apierr.Detail{Reason: "r", Text: good},
				apierr.Detail{Reason: "r", Text: &apierr.Text{Code: "c", Values: apierr.Values{"v": errors.New("raw")}}}), 1},
		{"no apierr.Error", errors.New("raw"), 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := &counted{TB: t}
			apierrtest.TextsAreSent(c, tc.err)
			if len(c.failed) != tc.want {
				t.Errorf("failed %d times: %q, want %d", len(c.failed), c.failed, tc.want)
			}
		})
	}
}
