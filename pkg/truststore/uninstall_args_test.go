// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"slices"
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

func TestPowershellEnv(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		parent []string
		extra  []string
		want   []string
	}{
		{
			"drops PowerShell 7's module path",
			[]string{`PATH=C:\Windows`, `PSModulePath=C:\Program Files\PowerShell\7\Modules`},
			[]string{"TRUSTSTORE_CN=trellis"},
			[]string{`PATH=C:\Windows`, "TRUSTSTORE_CN=trellis"},
		},
		{
			"matches the name in any case",
			[]string{`psmodulepath=x`, `PSMODULEPATH=y`, `HOME=h`},
			nil,
			[]string{`HOME=h`},
		},
		{
			"keeps names that only start with it",
			[]string{`PSModulePathExtra=x`},
			nil,
			[]string{`PSModulePathExtra=x`},
		},
		{"no parent", nil, []string{"A=b"}, []string{"A=b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := powershellEnv(tt.parent, tt.extra...)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("powershellEnv = %q, want %q", got, tt.want)
			}
		})
	}
}
