// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"testing"
)

func TestKeychainItemMissing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		out  string
		want bool
	}{
		{
			"no trust settings",
			"SecTrustSettingsRemoveTrustSettings: The specified item could not be found in the keychain.\n",
			true,
		},
		{
			"certificate already deleted",
			"security: SecKeychainItemDelete: The specified item could not be found in the keychain.",
			true,
		},
		{"permission failure", "SecTrustSettingsRemoveTrustSettings: authorization denied", false},
		{"locked keychain", "User interaction is not allowed.", false},
		{"empty", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := keychainItemMissing([]byte(tc.out)); got != tc.want {
				t.Errorf("keychainItemMissing(%q) = %v, want %v", tc.out, got, tc.want)
			}
		})
	}
}
