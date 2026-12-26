// SPDX-License-Identifier: BUSL-1.1

package redact_test

import (
	"encoding/hex"
	"math/rand/v2"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

// One random identifier in a hundred holds digits that pass for a card number, and a
// log is of no use when the one to look for has been cut. Three in ten million of 32
// digits have no letter, and those count as a card number.
func TestRandomIdentifiersStayWhole(t *testing.T) {
	t.Parallel()
	var source *rand.ChaCha8
	digits := func(size int) func() string {
		return func() string {
			b := make([]byte, size)
			_, _ = source.Read(b)
			return hex.EncodeToString(b)
		}
	}
	for name, next := range map[string]func() string{
		"UUID": func() string {
			b := make([]byte, 16)
			_, _ = source.Read(b)
			b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
			h := hex.EncodeToString(b)
			return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
		},
		"token": digits(16), "commit": digits(20), "SHA-256": digits(32), "SHA-512": digits(64),
	} {
		source = rand.NewChaCha8([32]byte{})
		cut, total := 0, 5_000
		for range total {
			if line := "run " + next() + " ended"; redact.String(line) != line {
				cut++
			}
		}
		if cut > 0 {
			t.Errorf("%s: %d of %d cut", name, cut, total)
		}
	}
}
