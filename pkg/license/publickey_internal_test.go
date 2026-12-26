// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// publicKeySHA256 is the fingerprint that the tool prints when it makes the
// signing key. Take it from there, never from licensePublicKeyB64.
const publicKeySHA256 = "317065b3bab442c654974825d7d627b3c18e0c213d5bc93cfbb2fcf65cab8c09"

func TestTheShippedPublicKey(t *testing.T) {
	t.Parallel()
	sum := sha256.Sum256(NewProductionVerifier(ProductPolicy{}).pub)
	if got := hex.EncodeToString(sum[:]); got != publicKeySHA256 {
		t.Errorf("SHA-256 of the public key = %s, want %s", got, publicKeySHA256)
	}
}
