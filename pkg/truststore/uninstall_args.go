// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"strings"
)

// systemKeychain is the macOS system-wide keychain that ships trusted roots
// for the whole machine. Adding a cert here is equivalent to a system admin
// dropping it into Keychain Access → System → Certificates and marking it
// "Always Trust" for SSL.
const systemKeychain = "/Library/Keychains/System.keychain"

// securityDeleteArgs is the `security` argv that deletes exactly cert from the
// system keychain, with its trust settings. -Z takes the SHA-256 (or SHA-1)
// hash; nothing is matched by name or serial, so another certificate with the
// same common name survives.
func securityDeleteArgs(cert *x509.Certificate) []string {
	sum := sha256.Sum256(cert.Raw)
	return []string{"delete-certificate", "-Z", strings.ToUpper(hex.EncodeToString(sum[:])), "-t", systemKeychain}
}

// keychainItemMissing reports whether output from `security remove-trusted-cert`
// or `security delete-certificate` says the item is not there: the certificate
// has no admin trust settings (an operator removed the trust by hand) or is
// already out of the keychain. Either way the state uninstall wants already
// holds, so the caller treats it as done.
func keychainItemMissing(out []byte) bool {
	return strings.Contains(string(out), "The specified item could not be found in the keychain")
}
