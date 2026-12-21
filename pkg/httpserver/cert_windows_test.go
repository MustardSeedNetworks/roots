// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package httpserver_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// The Windows half of "the private key is owner-only". Mode bits do not exist
// here -- Stat reports 0666 for any ordinary file whatever os.WriteFile was
// passed -- so the promise is the file's DACL, and this asserts the exact set
// of trustees it grants. Exact, not "no Everyone ACE": a list of the accounts
// that must be absent is a list one can forget an entry from.
func TestEnsureCertificateWritesAnOwnerOnlyKey(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "server.key")
	if _, err := httpserver.EnsureCertificate(nil, filepath.Join(dir, "server.crt"), keyPath, httpserver.CertOptions{}); err != nil {
		t.Fatalf("EnsureCertificate: %v", err)
	}

	descriptor, infoErr := windows.GetNamedSecurityInfo(
		keyPath,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION,
	)
	if infoErr != nil {
		t.Fatalf("read key security info: %v", infoErr)
	}

	control, _, controlErr := descriptor.Control()
	if controlErr != nil {
		t.Fatalf("read descriptor control: %v", controlErr)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Error("key DACL is not protected; the directory's permissions are still inherited")
	}

	// SYSTEM and the account that wrote the key hold it; Administrators may
	// read its permissions and nothing else, so an elevated console can verify
	// the directory without being able to read the key.
	got := grantedACEs(t, descriptor)
	want := []string{
		"S-1-5-18 0x1f01ff",
		currentUserSID(t) + " 0x1f01ff",
		"S-1-5-32-544 0x20000",
	}
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Fatalf("key DACL grants %v; want exactly %v", got, want)
	}
}

// grantedACEs returns each allow ACE as "SID mask", sorted, with any other
// ACE type reported as-is so it fails the comparison.
func grantedACEs(t *testing.T, descriptor *windows.SECURITY_DESCRIPTOR) []string {
	t.Helper()
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("read key DACL: %v (nil: %v)", err, dacl == nil)
	}
	var aces []string
	for index := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, index, &ace); err != nil {
			t.Fatalf("read ACE %d: %v", index, err)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		entry := fmt.Sprintf("%s %#x", sid, ace.Mask)
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 {
			entry = fmt.Sprintf("type %d flags %#x for %s", ace.Header.AceType, ace.Header.AceFlags, entry)
		}
		aces = append(aces, entry)
	}
	sort.Strings(aces)
	return aces
}

// A key written before the read-control ACE is rewritten once, with the same
// bytes: the certificate, and so its fingerprint, do not change, and the next
// start has nothing to do.
func TestEnsureCertificateAddsReadControlToAnOlderKey(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	first, err := httpserver.EnsureCertificate(nil, certPath, keyPath, httpserver.CertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	older, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;" + currentUserSID(t) + ")")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := older.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetNamedSecurityInfo(keyPath, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}

	for start, wantLog := range []bool{true, false} {
		var buf bytes.Buffer
		got, err := httpserver.EnsureCertificate(slog.New(slog.NewJSONHandler(&buf, nil)), certPath, keyPath, httpserver.CertOptions{})
		if err != nil {
			t.Fatalf("start %d: %v", start, err)
		}
		if !bytes.Equal(got.Certificate[0], first.Certificate[0]) {
			t.Fatalf("start %d replaced the certificate", start)
		}
		if after, readErr := os.ReadFile(keyPath); readErr != nil || !bytes.Equal(after, before) {
			t.Fatalf("start %d changed the key bytes (%v)", start, readErr)
		}
		if logged := strings.Contains(buf.String(), "private key descriptor updated"); logged != wantLog {
			t.Fatalf("start %d logged the rewrite: %v; want %v\n%s", start, logged, wantLog, buf.String())
		}
	}
	descriptor, err := windows.GetNamedSecurityInfo(keyPath, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if got := grantedACEs(t, descriptor); !slices.Contains(got, "S-1-5-32-544 0x20000") {
		t.Fatalf("rewritten key grants %v; want Administrators read-control", got)
	}
}

// grantedTrustees returns the sorted SIDs the descriptor's DACL grants access
// to. Any ACE that is not a plain allow is reported as-is rather than skipped,
// so a deny or audit entry appearing here fails the comparison above instead
// of passing unnoticed.
func grantedTrustees(t *testing.T, descriptor *windows.SECURITY_DESCRIPTOR) []string {
	t.Helper()

	dacl, _, daclErr := descriptor.DACL()
	if daclErr != nil {
		t.Fatalf("read key DACL: %v", daclErr)
	}
	if dacl == nil {
		t.Fatal("key has a NULL DACL, which grants everyone full access")
	}

	var trustees []string
	for index := uint32(0); ; index++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, index, &ace); err != nil {
			break // past the last ACE
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			trustees = append(trustees, "non-allow ACE for "+sid.String())
			continue
		}
		trustees = append(trustees, sid.String())
	}
	sort.Strings(trustees)
	return trustees
}

func currentUserSID(t *testing.T) string {
	t.Helper()

	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("read process token user: %v", err)
	}
	return user.User.Sid.String()
}

// The certificate directory carries securedir's protected descriptor: exactly
// SYSTEM, Administrators and the account that created it.
func TestEnsureCertificateSecuresTheCertificateDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "certs")
	if _, err := httpserver.EnsureCertificate(nil, filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key"), httpserver.CertOptions{}); err != nil {
		t.Fatalf("EnsureCertificate: %v", err)
	}

	descriptor, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("read directory security info: %v", err)
	}
	got := grantedTrustees(t, descriptor)
	want := []string{"S-1-5-18", "S-1-5-32-544", currentUserSID(t)}
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("certificate directory grants %v; want exactly %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("certificate directory grants %v; want exactly %v", got, want)
		}
	}
}

// A valid pair planted in a directory that grants Everyone write access is not
// the server's identity: it is replaced.
func TestEnsureCertificateDoesNotLoadAPairFromAnUnverifiedDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "certs")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + currentUserSID(t) + ")(A;OICI;FW;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	err = windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath, planted := writePair(t, dir)

	got, err := httpserver.EnsureCertificate(nil, certPath, keyPath, httpserver.CertOptions{})
	if err != nil {
		t.Fatalf("EnsureCertificate: %v", err)
	}
	if bytes.Equal(got.Certificate[0], planted.Certificate[0]) {
		t.Fatal("the planted certificate was loaded as the server's identity")
	}
}

// restrictKey gives a planted key the DACL EnsureCertificate writes: SYSTEM and
// the writing account hold it, Administrators may read its permissions only.
func restrictKey(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;" + currentUserSID(t) + ")(A;;RC;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}
