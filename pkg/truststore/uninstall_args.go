// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strconv"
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

// removeScript deletes the LocalMachine\Root entries whose DER bytes equal the
// certificate in TRUSTSTORE_DER_B64, comparing case-sensitively, and prints how
// many it removed. It is a constant: the certificate travels in the
// environment, never interpolated into the script.
const removeScript = `$ErrorActionPreference = 'Stop'
$want = $env:TRUSTSTORE_DER_B64
$hits = @(Get-ChildItem Cert:\LocalMachine\Root | Where-Object { [Convert]::ToBase64String($_.RawData) -ceq $want })
if ($hits.Count -gt 1) { throw "refusing to remove $($hits.Count) certificates" }
$hits | Remove-Item
Write-Output "removed=$($hits.Count)"`

// removedEnv names the variable carrying the certificate to [removeScript].
const removedEnv = "TRUSTSTORE_DER_B64"

// powershellRemoveCmd returns the powershell.exe argv and extra environment
// that remove exactly cert from LocalMachine\Root.
func powershellRemoveCmd(cert *x509.Certificate) (args, env []string) {
	return []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", removeScript},
		[]string{removedEnv + "=" + base64.StdEncoding.EncodeToString(cert.Raw)}
}

// parseRemoved reads the "removed=N" line [removeScript] prints. The script
// throws before removing anything if more than one certificate matches, so
// the result is exactly 0 or 1.
func parseRemoved(out []byte) (int, error) {
	for line := range strings.SplitSeq(string(out), "\n") {
		if n, ok := strings.CutPrefix(strings.TrimSpace(line), "removed="); ok {
			count, err := strconv.Atoi(n)
			if err != nil || count < 0 || count > 1 {
				return 0, fmt.Errorf("unexpected removal count %q: %s", n, trimError(out))
			}
			return count, nil
		}
	}
	return 0, fmt.Errorf("could not tell whether the certificate was removed: %s", trimError(out))
}

// listScript prints, one per line as base64 DER, the LocalMachine\Root
// certificates whose subject common name equals TRUSTSTORE_CN. Like
// [removeScript] it is a constant and takes its input from the environment.
const listScript = `$ErrorActionPreference = 'Stop'
$want = $env:TRUSTSTORE_CN
Get-ChildItem Cert:\LocalMachine\Root |
  Where-Object { $_.GetNameInfo([System.Security.Cryptography.X509Certificates.X509NameType]::SimpleName, $false) -ceq $want } |
  ForEach-Object { 'cert=' + [Convert]::ToBase64String($_.RawData) }`

// listedEnv names the variable carrying the common name to [listScript].
const listedEnv = "TRUSTSTORE_CN"

// powershellListCmd returns the powershell.exe argv and extra environment
// that list LocalMachine\Root certificates named commonName.
func powershellListCmd(commonName string) (args, env []string) {
	return []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", listScript},
		[]string{listedEnv + "=" + commonName}
}

// powershellEnv is the environment for a powershell.exe child: parent without
// PSModulePath, then extra. Started from PowerShell 7, the parent's
// PSModulePath points Windows PowerShell 5.1 at 7's modules, so
// Microsoft.PowerShell.Security fails to load and there is no Cert: drive.
// Without the variable 5.1 builds its own default. Windows environment names
// are case-insensitive.
func powershellEnv(parent []string, extra ...string) []string {
	env := make([]string, 0, len(parent)+len(extra))
	for _, kv := range parent {
		name, _, _ := strings.Cut(kv, "=")
		if !strings.EqualFold(name, "PSModulePath") {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}

// parseListed reads [listScript]'s output, keeping certificates that parse and
// carry exactly commonName.
func parseListed(out []byte, commonName string) []certData {
	var found []certData
	for line := range strings.SplitSeq(string(out), "\n") {
		b64, ok := strings.CutPrefix(strings.TrimSpace(line), "cert=")
		if !ok {
			continue
		}
		der, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			continue
		}
		found = append(found, parseCerts(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), commonName)...)
	}
	return found
}
