// SPDX-License-Identifier: BUSL-1.1

package credstore

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

const (
	testHash   = "$argon2id$v=19$m=65536,t=3,p=4$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"
	testTOTP   = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	secondHash = "$argon2id$v=19$m=65536,t=3,p=4$b3RoZXJzYWx0$b3RoZXJoYXNob3RoZXJoYXNob3RoZXJoYXNob3RoZXI"
)

func trust(t *testing.T) securedir.Options {
	t.Helper()
	opts, err := ProcessTrust()
	if err != nil {
		t.Fatalf("ProcessTrust: %v", err)
	}
	return opts
}

// openAt opens a store in a fresh directory under base.
func openAt(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir, Options{Trust: trust(t)})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func newDir(t *testing.T) string { return filepath.Join(t.TempDir(), "auth") }

func passkeyFor(id string, counter uint32) Passkey {
	return Passkey{
		Name:      "laptop " + id,
		CreatedAt: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC),
		Credential: webauthn.Credential{
			ID:              []byte(id),
			PublicKey:       []byte("public-key-" + id),
			AttestationType: "none",
			Transport:       nil,
			Authenticator:   webauthn.Authenticator{AAGUID: bytes.Repeat([]byte{7}, 16), SignCount: counter},
		},
	}
}

func claim(t *testing.T, s *Store) {
	t.Helper()
	err := s.Update(func(a *Account) error {
		a.Username, a.PasswordHash, a.TOTPSecret = "admin", testHash, testTOTP
		a.Passkeys = []Passkey{passkeyFor("one", 1), passkeyFor("two", 2)}
		return nil
	})
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
}

func mustAccount(t *testing.T, s *Store) Account {
	t.Helper()
	a, err := s.Account()
	if err != nil {
		t.Fatalf("Account: %v", err)
	}
	return a
}

func TestUnclaimedStoreWritesNothing(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	if _, err := s.Account(); !errors.Is(err, ErrUnclaimed) {
		t.Fatalf("Account = %v; want ErrUnclaimed", err)
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unclaimed directory holds %v (err %v); want empty", entries, err)
	}
	if err = s.ClearSecondFactors(); !errors.Is(err, ErrUnclaimed) {
		t.Errorf("ClearSecondFactors = %v; want ErrUnclaimed", err)
	}
	if err = s.RotateKey(); !errors.Is(err, ErrUnclaimed) {
		t.Errorf("RotateKey = %v; want ErrUnclaimed", err)
	}
}

func TestRoundTripSurvivesReopen(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	want := mustAccount(t, s)

	got := mustAccount(t, openAt(t, dir))
	if got.Username != "admin" || got.PasswordHash != testHash || got.TOTPSecret != testTOTP {
		t.Errorf("account after reopen = %+v", got)
	}
	if got.Epoch != 1 || len(got.UserHandle) != userHandleBytes || !bytes.Equal(got.UserHandle, want.UserHandle) {
		t.Errorf("epoch/handle after reopen = %d/%x; want 1/%x", got.Epoch, got.UserHandle, want.UserHandle)
	}
	if len(got.Passkeys) != 2 || got.Passkeys[1].Credential.Authenticator.SignCount != 2 ||
		!bytes.Equal(got.Passkeys[0].Credential.ID, []byte("one")) || !got.Passkeys[0].CreatedAt.Equal(want.Passkeys[0].CreatedAt) {
		t.Errorf("passkeys after reopen = %+v", got.Passkeys)
	}
}

func TestSecretsAreNotInTheFileInTheClear(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	sealed, err := os.ReadFile(filepath.Join(s.dir, sealedName))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{testTOTP, testHash, "admin", "public-key-one"} {
		if bytes.Contains(sealed, []byte(secret)) {
			t.Errorf("sealed file contains %q in the clear", secret)
		}
	}
	if !bytes.HasPrefix(sealed, []byte(sealTag)) {
		t.Errorf("sealed file does not start with the format tag")
	}
}

func TestUpdateManagesEpochAndHandle(t *testing.T) {
	s := openAt(t, newDir(t))
	claim(t, s)
	first := mustAccount(t, s)

	steps := []struct {
		name      string
		fn        func(*Account) error
		wantEpoch uint64
	}{
		{"passkey counter update keeps the epoch", func(a *Account) error {
			a.Passkeys[0].Credential.Authenticator.SignCount = 9
			return nil
		}, 1},
		{"disabling TOTP keeps the epoch", func(a *Account) error { a.TOTPSecret = ""; return nil }, 1},
		{"password change bumps the epoch", func(a *Account) error { a.PasswordHash = secondHash; return nil }, 2},
		{"caller cannot set epoch or handle", func(a *Account) error {
			a.Epoch, a.UserHandle = 99, bytes.Repeat([]byte{1}, userHandleBytes)
			return nil
		}, 2},
	}
	for _, step := range steps {
		if err := s.Update(step.fn); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		got := mustAccount(t, s)
		if got.Epoch != step.wantEpoch || !bytes.Equal(got.UserHandle, first.UserHandle) {
			t.Errorf("%s: epoch %d handle %x; want %d, original handle", step.name, got.Epoch, got.UserHandle, step.wantEpoch)
		}
	}
}

func TestUpdateRefusalsLeaveTheAccountUnchanged(t *testing.T) {
	s := openAt(t, newDir(t))
	claim(t, s)
	before := mustAccount(t, s)
	boom := errors.New("callback refused")

	tests := []struct {
		name string
		fn   func(*Account) error
		want error
	}{
		{"callback error", func(a *Account) error { a.Username = "changed"; return boom }, boom},
		{"empty username", func(a *Account) error { a.Username = ""; return nil }, ErrInvalid},
		{"padded username", func(a *Account) error { a.Username = " admin"; return nil }, ErrInvalid},
		{"no password hash", func(a *Account) error { a.PasswordHash = ""; return nil }, ErrInvalid},
		{"duplicate passkey", func(a *Account) error { a.Passkeys = append(a.Passkeys, a.Passkeys[0]); return nil }, ErrInvalid},
		{"nameless passkey", func(a *Account) error { a.Passkeys[0].Name = ""; return nil }, ErrInvalid},
		{"passkey without key", func(a *Account) error { a.Passkeys[0].Credential.PublicKey = nil; return nil }, ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := s.Update(tt.fn); !errors.Is(err, tt.want) {
				t.Fatalf("Update = %v; want %v", err, tt.want)
			}
			after := mustAccount(t, s)
			if after.Username != before.Username || len(after.Passkeys) != len(before.Passkeys) ||
				after.Passkeys[0].Name != before.Passkeys[0].Name || after.Epoch != before.Epoch {
				t.Errorf("account changed after a refused update: %+v", after)
			}
		})
	}
}

func TestAccountIsADeepCopy(t *testing.T) {
	s := openAt(t, newDir(t))
	claim(t, s)
	a := mustAccount(t, s)
	a.Passkeys[0].Credential.ID[0] = 'X'
	a.Passkeys[0].Name = "mutated"
	a.UserHandle[0] ^= 0xff
	b := mustAccount(t, s)
	if b.Passkeys[0].Name == "mutated" || b.Passkeys[0].Credential.ID[0] == 'X' || b.UserHandle[0] == a.UserHandle[0] {
		t.Errorf("mutating a returned account changed the store: %+v", b.Passkeys[0])
	}
}

func TestClearSecondFactors(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	if err := s.ClearSecondFactors(); err != nil {
		t.Fatalf("ClearSecondFactors: %v", err)
	}
	for name, got := range map[string]Account{"memory": mustAccount(t, s), "disk": mustAccount(t, openAt(t, dir))} {
		if got.TOTPSecret != "" || len(got.Passkeys) != 0 {
			t.Errorf("%s: factors survive recovery: totp %q, %d passkeys", name, got.TOTPSecret, len(got.Passkeys))
		}
		if got.Username != "admin" || got.PasswordHash != testHash || got.Epoch != 2 {
			t.Errorf("%s: account after clearing = %+v; want same login, epoch 2", name, got)
		}
	}
}

func TestRecoveryIsOneWrite(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	writes := 0
	s.write = func(path string, data []byte, opts securedir.Options) error {
		writes++
		return securedir.WriteFile(path, data, opts)
	}
	err := s.Update(func(a *Account) error {
		a.PasswordHash, a.TOTPSecret, a.Passkeys = secondHash, "", nil
		return nil
	})
	if err != nil || writes != 1 {
		t.Fatalf("recovery update: err %v after %d writes; want one write", err, writes)
	}
	got := mustAccount(t, openAt(t, dir))
	if got.PasswordHash != secondHash || got.TOTPSecret != "" || len(got.Passkeys) != 0 || got.Epoch != 2 {
		t.Errorf("recovered account = %+v", got)
	}
}

func TestTamperIsDetected(t *testing.T) {
	dir := newDir(t)
	claim(t, openAt(t, dir))
	path := filepath.Join(dir, sealedName)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	nonce := headerBytes
	cases := []struct {
		name   string
		mutate func([]byte) []byte
		want   error
	}{
		{"tag", func(b []byte) []byte { b[0] ^= 1; return b }, ErrCorrupt},
		{"version", func(b []byte) []byte { b[len(sealTag)] ^= 1; return b }, ErrCorrupt},
		{"key id", func(b []byte) []byte { b[len(sealTag)+1] ^= 1; return b }, ErrKeyMissing},
		{"nonce", func(b []byte) []byte { b[nonce] ^= 1; return b }, ErrCorrupt},
		{"first ciphertext byte", func(b []byte) []byte { b[nonce+12] ^= 1; return b }, ErrCorrupt},
		{"last byte of the auth tag", func(b []byte) []byte { b[len(b)-1] ^= 1; return b }, ErrCorrupt},
		{"truncated", func(b []byte) []byte { return b[:len(b)-1] }, ErrCorrupt},
		{"truncated to the header", func(b []byte) []byte { return b[:headerBytes] }, ErrCorrupt},
		{"appended byte", func(b []byte) []byte { return append(b, 0) }, ErrCorrupt},
		{"empty", func([]byte) []byte { return nil }, ErrCorrupt},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			mutated := tt.mutate(bytes.Clone(original))
			if err := os.WriteFile(path, mutated, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Open(dir, Options{Trust: trust(t)})
			if !errors.Is(err, tt.want) {
				t.Fatalf("Open = %v; want %v", err, tt.want)
			}
		})
	}
}

func TestExistingStoreWithoutItsKeyIsNeverUnclaimed(t *testing.T) {
	dir := newDir(t)
	claim(t, openAt(t, dir))

	if err := os.Remove(filepath.Join(dir, keyName)); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, Options{Trust: trust(t)}); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("Open without key file = %v; want ErrKeyMissing", err)
	}

	other, err := newKey()
	if err != nil {
		t.Fatal(err)
	}
	data, err := keyring{Current: other}.encode()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, keyName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(dir, Options{Trust: trust(t)}); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("Open with a different key = %v; want ErrKeyMissing", err)
	}
}

func TestSameKeyIDWithWrongKeyBytesFailsAuthentication(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	forged := keyring{Current: key{ID: s.ring.Current.ID, Bytes: bytes.Repeat([]byte{9}, keyBytes)}}
	data, err := forged.encode()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, keyName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(dir, Options{Trust: trust(t)}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open = %v; want ErrCorrupt", err)
	}
}

func TestKeyFileWithoutSealedFileIsUnclaimed(t *testing.T) {
	dir := newDir(t)
	claim(t, openAt(t, dir))
	if err := os.Remove(filepath.Join(dir, sealedName)); err != nil {
		t.Fatal(err)
	}
	s := openAt(t, dir)
	if _, err := s.Account(); !errors.Is(err, ErrUnclaimed) {
		t.Fatalf("Account = %v; want ErrUnclaimed", err)
	}
	claim(t, s)
	if mustAccount(t, openAt(t, dir)).Username != "admin" {
		t.Error("store did not recover from a leftover key file")
	}
}

func TestMalformedKeyFileIsRefused(t *testing.T) {
	dir := newDir(t)
	claim(t, openAt(t, dir))
	for name, content := range map[string]string{
		"not json":      "nope",
		"short key":     `{"version":1,"current":{"id":"AAAAAAAAAAA=","key":"AAAA"}}`,
		"wrong version": `{"version":2}`,
		"unknown field": `{"version":1,"extra":true}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, keyName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(dir, Options{Trust: trust(t)}); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: Open = %v; want ErrCorrupt", name, err)
		}
	}
}

func TestSealedFileThatIsALinkIsRefused(t *testing.T) {
	dir := newDir(t)
	claim(t, openAt(t, dir))
	real := filepath.Join(dir, sealedName)
	moved := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Rename(real, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, real); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Open(dir, Options{Trust: trust(t)}); err == nil {
		t.Fatal("Open followed a symbolic link in place of the sealed file")
	}
}

func TestOversizedFileIsRefused(t *testing.T) {
	dir := newDir(t)
	claim(t, openAt(t, dir))
	if err := os.WriteFile(filepath.Join(dir, sealedName), make([]byte, maxRecordBytes+4<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, Options{Trust: trust(t)}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open = %v; want ErrCorrupt", err)
	}
}

func TestRotateKey(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	oldKey := s.ring.Current

	if err := s.RotateKey(); err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	if bytes.Equal(s.ring.Current.ID, oldKey.ID) || s.ring.Previous != nil {
		t.Fatalf("ring after rotation = %+v; want a new current key and no previous", s.ring)
	}
	reopened := openAt(t, dir)
	if got := mustAccount(t, reopened); got.TOTPSecret != testTOTP || len(got.Passkeys) != 2 {
		t.Errorf("account after rotation = %+v", got)
	}
	data, err := os.ReadFile(filepath.Join(dir, keyName))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, oldKey.Bytes) || bytes.Contains(data, []byte("previous")) {
		t.Error("key file still holds the old key after rotation")
	}
}

// TestRotateKeyCrashPoints writes the key file and the sealed file the way an
// interrupted RotateKey leaves them and checks that the store still opens.
func TestRotateKeyCrashPoints(t *testing.T) {
	for _, failAt := range []int{1, 2, 3} {
		t.Run(strconv.Itoa(failAt), func(t *testing.T) {
			dir := newDir(t)
			s := openAt(t, dir)
			claim(t, s)
			writes := 0
			s.write = func(path string, data []byte, opts securedir.Options) error {
				writes++
				if writes == failAt {
					return errors.New("crash")
				}
				return securedir.WriteFile(path, data, opts)
			}
			if err := s.RotateKey(); err == nil {
				t.Fatal("RotateKey succeeded despite the injected crash")
			}
			reopened := openAt(t, dir)
			if got := mustAccount(t, reopened); got.Username != "admin" || len(got.Passkeys) != 2 {
				t.Fatalf("account after crash at write %d = %+v", failAt, got)
			}
			if err := reopened.Update(func(a *Account) error { a.TOTPSecret = ""; return nil }); err != nil {
				t.Fatalf("Update after crash: %v", err)
			}
			if mustAccount(t, openAt(t, dir)).TOTPSecret != "" {
				t.Error("update after crash was not durable")
			}
		})
	}
}

func TestFailedWriteLeavesTheAccountUnchangedAndResyncs(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	s.write = func(string, []byte, securedir.Options) error { return errors.New("disk full") }
	err := s.Update(func(a *Account) error { a.TOTPSecret = ""; return nil })
	if err == nil {
		t.Fatal("Update succeeded although the write failed")
	}
	if mustAccount(t, s).TOTPSecret != testTOTP {
		t.Error("memory changed although the write failed")
	}
}

// A write that reports failure after the rename happened must not leave memory
// behind the disk: the next login would use a stale second factor.
func TestFailureAfterRenameResyncsFromDisk(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	s.write = func(path string, data []byte, opts securedir.Options) error {
		if err := securedir.WriteFile(path, data, opts); err != nil {
			return err
		}
		return errors.New("lost the acknowledgement")
	}
	if err := s.Update(func(a *Account) error { a.TOTPSecret = ""; return nil }); err == nil {
		t.Fatal("Update succeeded although the write reported failure")
	}
	if got := mustAccount(t, s); got.TOTPSecret != "" {
		t.Errorf("memory TOTP %q after a write that did land; want it to match the disk", got.TOTPSecret)
	}
}

func TestStoreRefusesEverythingWhenResyncFails(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	s.write = func(path string, data []byte, opts securedir.Options) error {
		return errors.Join(os.WriteFile(path, []byte("garbage"), 0o600), errors.New("torn write"))
	}
	if err := s.Update(func(a *Account) error { a.TOTPSecret = ""; return nil }); err == nil {
		t.Fatal("Update succeeded")
	}
	if _, err := s.Account(); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Account after unreadable resync = %v; want ErrCorrupt", err)
	}
	if err := s.Update(func(*Account) error { return nil }); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Update after unreadable resync = %v; want ErrCorrupt", err)
	}
}

func TestWritesLeaveNoTemporaryFiles(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	for range 3 {
		if err := s.Update(func(a *Account) error { a.Passkeys[0].Credential.Authenticator.SignCount++; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	if len(names) != 2 || !names[sealedName] || !names[keyName] {
		t.Errorf("directory holds %v; want exactly the sealed file and the key file", names)
	}
}

func TestConcurrentUpdatesAreSerialised(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	const workers = 16
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			err := s.Update(func(a *Account) error { a.Passkeys[0].Credential.Authenticator.SignCount++; return nil })
			if err != nil {
				t.Errorf("Update: %v", err)
			}
		})
	}
	wg.Wait()
	if got := mustAccount(t, openAt(t, dir)).Passkeys[0].Credential.Authenticator.SignCount; got != 1+workers {
		t.Errorf("sign count = %d; want %d (a lost update)", got, 1+workers)
	}
}

func TestOpenRefusesAnInvalidTrustSID(t *testing.T) {
	_, err := Open(newDir(t), Options{Trust: securedir.Options{ExtraTrustedSIDs: []string{"S-1-5-21-x"}}})
	if err == nil {
		t.Fatal("Open accepted a malformed SID")
	}
}

func TestOpenRefusesARelativePath(t *testing.T) {
	if _, err := Open("auth", Options{Trust: trust(t)}); err == nil {
		t.Fatal("Open accepted a relative directory")
	}
}

func TestTrustForSID(t *testing.T) {
	tests := []struct {
		sid  string
		want []string
	}{
		{"S-1-5-18", nil},
		{"S-1-5-80-1-2-3-4-5", []string{"S-1-5-80-1-2-3-4-5"}},
		{"S-1-5-21-1-2-3-1001", []string{"S-1-5-21-1-2-3-1001"}},
	}
	for _, tt := range tests {
		got := trustForSID(tt.sid)
		if len(got.ExtraTrustedSIDs) != len(tt.want) || (len(tt.want) == 1 && got.ExtraTrustedSIDs[0] != tt.want[0]) {
			t.Errorf("trustForSID(%q) = %v; want %v", tt.sid, got.ExtraTrustedSIDs, tt.want)
		}
		if got.ExcludeAdministrators {
			t.Errorf("trustForSID(%q) excludes administrators", tt.sid)
		}
	}
}

func TestClaim(t *testing.T) {
	dir := newDir(t)
	s := openAt(t, dir)
	if err := s.Claim("admin", testHash); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	got := mustAccount(t, openAt(t, dir))
	if got.Username != "admin" || got.PasswordHash != testHash || got.Epoch != 1 {
		t.Errorf("account after Claim = %+v; want admin, the hash, epoch 1", got)
	}
	if err := s.Claim("intruder", secondHash); !errors.Is(err, ErrClaimed) {
		t.Fatalf("second Claim = %v; want ErrClaimed", err)
	}
	if after := mustAccount(t, s); after.Username != "admin" || after.PasswordHash != testHash {
		t.Errorf("a refused Claim changed the account: %+v", after)
	}
}

func TestResetPassword(t *testing.T) {
	tests := []struct {
		name string
		hash string
	}{
		{"new password", secondHash},
		// The same password still ends every session: recovery is the
		// operator saying the old sessions are not theirs.
		{"same password", testHash},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newDir(t)
			s := openAt(t, dir)
			claim(t, s)
			if err := s.ResetPassword(tt.hash); err != nil {
				t.Fatalf("ResetPassword: %v", err)
			}
			for where, got := range map[string]Account{"memory": mustAccount(t, s), "disk": mustAccount(t, openAt(t, dir))} {
				if got.PasswordHash != tt.hash || got.TOTPSecret != "" || len(got.Passkeys) != 0 || got.Epoch != 2 {
					t.Errorf("%s: account after reset = %+v; want the hash, no factors, epoch 2", where, got)
				}
			}
		})
	}
}

func TestResetPasswordUnclaimed(t *testing.T) {
	if err := openAt(t, newDir(t)).ResetPassword(testHash); !errors.Is(err, ErrUnclaimed) {
		t.Fatalf("ResetPassword on an empty store = %v; want ErrUnclaimed", err)
	}
}

func TestClaimed(t *testing.T) {
	s := openAt(t, newDir(t))
	if claimed, err := s.Claimed(); claimed || err != nil {
		t.Fatalf("Claimed on an empty store = %v, %v; want false, nil", claimed, err)
	}
	if err := s.Claim("admin", testHash); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if claimed, err := s.Claimed(); !claimed || err != nil {
		t.Fatalf("Claimed after Claim = %v, %v; want true, nil", claimed, err)
	}
}

func TestClaimedAt(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "store")
	if claimed, err := ClaimedAt(missing, Options{Trust: trust(t)}); claimed || err != nil {
		t.Fatalf("ClaimedAt(missing) = %v, %v; want false, nil", claimed, err)
	}
	if _, err := os.Lstat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ClaimedAt created the missing directory: %v", err)
	}
	dir := newDir(t)
	if err := openAt(t, dir).Claim("admin", testHash); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if claimed, err := ClaimedAt(dir, Options{Trust: trust(t)}); !claimed || err != nil {
		t.Fatalf("ClaimedAt(claimed) = %v, %v; want true, nil", claimed, err)
	}
}
