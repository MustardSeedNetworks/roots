// SPDX-License-Identifier: BUSL-1.1

// Package apierrtest checks the texts a product's errors name by code, for tests.
package apierrtest

import (
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// TextsAreSent fails for each text of err, its own and its findings', that a client
// would never get ([apierr.Text.Check]). A product runs it over every code it has,
// each with the values it sends. An err that is no [apierr.Error] fails too.
func TextsAreSent(t testing.TB, err error) {
	t.Helper()
	e, ok := apierr.As(err)
	if !ok {
		t.Errorf("%v is no apierr.Error", err)
		return
	}
	if e.Text != nil {
		if textErr := e.Text.Check(); textErr != nil {
			t.Errorf("error %q: %v", e.Message, textErr)
		}
	}
	for i, d := range e.Details {
		if d.Text == nil {
			continue
		}
		if textErr := d.Text.Check(); textErr != nil {
			t.Errorf("finding %d, %q: %v", i, d.Reason, textErr)
		}
	}
}
