// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package truststore

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestSystemTool(t *testing.T) {
	t.Parallel()
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for _, elem := range [][]string{{"certutil.exe"}, {"WindowsPowerShell", "v1.0", "powershell.exe"}} {
		got, err := systemTool(elem...)
		if err != nil {
			t.Fatalf("systemTool(%q): %v", elem, err)
		}
		if !filepath.IsAbs(got) || !strings.HasPrefix(got, dir+string(filepath.Separator)) {
			t.Fatalf("systemTool(%q) = %q, not under %q", elem, got, dir)
		}
		if _, err := os.Stat(got); err != nil {
			t.Fatalf("systemTool(%q): %v", elem, err)
		}
	}
}

// TestPowershellUnderPwsh7Env runs list and remove with the PSModulePath a
// PowerShell 7 parent hands its children. Inherited, it makes Windows
// PowerShell 5.1 load 7's Microsoft.PowerShell.Security and lose the Cert:
// drive. Neither call changes the store: the common name and the certificate
// are new, so list finds nothing and remove removes nothing.
func TestPowershellUnderPwsh7Env(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh.exe")
	if err != nil {
		t.Skip("PowerShell 7 is not installed")
	}
	// What a pwsh parent passes to its children: its own module path first.
	out, err := exec.CommandContext(t.Context(), pwsh, "-NoProfile", "-NonInteractive", "-Command",
		"[Console]::Out.Write($env:PSModulePath)").Output()
	if err != nil {
		t.Fatalf("read PowerShell 7's PSModulePath: %v", err)
	}
	t.Setenv("PSModulePath", string(out))

	cd := unusedCert(t)
	t.Run("list", func(t *testing.T) {
		found, _, err := trustedPlatform(t.Context(), "", cd.cert.Subject.CommonName)
		if err != nil {
			t.Fatalf("trustedPlatform: %v", err)
		}
		if len(found) != 0 {
			t.Fatalf("trustedPlatform found %d certificates named %q", len(found), cd.cert.Subject.CommonName)
		}
	})
	t.Run("remove", func(t *testing.T) {
		res, err := uninstallPlatform(t.Context(), "", cd)
		if err != nil {
			t.Fatalf("uninstallPlatform: %v", err)
		}
		if len(res.Stores) != 0 || len(res.Skipped) != 1 {
			t.Fatalf("uninstallPlatform = %+v, want one skip", res)
		}
	})
}

// unusedCert is a self-signed certificate no store holds.
func unusedCert(t *testing.T) certData {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "roots truststore test " + serial.String()},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return certData{cert: cert, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}
