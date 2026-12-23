// SPDX-License-Identifier: BUSL-1.1

package credstore

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var usedAt = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func passkeyID(raw string) string { return passkeyFor(raw, 0).ID() }

// claimedEpoch is the epoch claim leaves the account at.
const claimedEpoch = 1

func TestPasskeyID(t *testing.T) {
	t.Parallel()
	if got := passkeyFor("one", 1).ID(); got != "b25l" {
		t.Fatalf("ID = %q, want the credential ID base64url-encoded", got)
	}
}

func TestResolvePasskey(t *testing.T) {
	t.Parallel()
	s := openAt(t, newDir(t))
	claim(t, s)
	acct := mustAccount(t, s)
	other := bytes.Repeat([]byte{9}, userHandleBytes)
	for _, tc := range []struct {
		name   string
		rawID  []byte
		handle []byte
		ok     bool
	}{
		{"held credential, account handle", []byte("one"), acct.UserHandle, true},
		{"held credential, another handle", []byte("one"), other, false},
		{"unknown credential", []byte("three"), acct.UserHandle, false},
		{"no handle", []byte("one"), nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			user, err := s.ResolvePasskey(tc.rawID, tc.handle)
			if !tc.ok {
				if !errors.Is(err, ErrPasskeyUnknown) {
					t.Fatalf("got %v, want ErrPasskeyUnknown", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(user.WebAuthnID(), acct.UserHandle) || user.WebAuthnName() != "admin" ||
				len(user.WebAuthnCredentials()) != 2 {
				t.Fatal("resolved user is not the account")
			}
		})
	}
	t.Run("unclaimed", func(t *testing.T) {
		t.Parallel()
		if _, err := openAt(t, newDir(t)).ResolvePasskey([]byte("one"), nil); !errors.Is(err, ErrUnclaimed) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestPasskeyUser(t *testing.T) {
	t.Parallel()
	s := openAt(t, newDir(t))
	claim(t, s)
	user, err := s.PasskeyUser()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(user.WebAuthnID(), mustAccount(t, s).UserHandle) || len(user.WebAuthnCredentials()) != 2 {
		t.Fatal("user is not the account with its credentials")
	}
}

func TestAddPasskey(t *testing.T) {
	t.Parallel()
	t.Run("stored and kept across a reopen", func(t *testing.T) {
		t.Parallel()
		dir := newDir(t)
		s := openAt(t, dir)
		claim(t, s)
		added, err := s.AddPasskey(claimedEpoch, "Phone", passkeyFor("three", 0).Credential, usedAt)
		if err != nil {
			t.Fatal(err)
		}
		if added.ID() != passkeyID("three") {
			t.Fatalf("added ID = %q", added.ID())
		}
		got := mustAccount(t, openAt(t, dir)).Passkeys
		if len(got) != 3 || got[2].Name != "Phone" || !got[2].CreatedAt.Equal(usedAt) || !got[2].LastUsedAt.IsZero() {
			t.Fatalf("stored passkeys = %+v", got)
		}
	})
	for _, tc := range []struct {
		name    string
		passkey string
		label   string
		want    error
	}{
		{"credential already held", "one", "Again", ErrInvalid},
		{"empty name", "three", "", ErrInvalid},
		{"padded name", "three", " Phone", ErrInvalid},
		{"name too long", "three", strings.Repeat("é", MaxPasskeyNameRunes+1), ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := openAt(t, newDir(t))
			claim(t, s)
			if _, err := s.AddPasskey(claimedEpoch, tc.label, passkeyFor(tc.passkey, 0).Credential, usedAt); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if n := len(mustAccount(t, s).Passkeys); n != 2 {
				t.Fatalf("refused add left %d passkeys", n)
			}
		})
	}
	t.Run("longest name", func(t *testing.T) {
		t.Parallel()
		s := openAt(t, newDir(t))
		claim(t, s)
		if _, err := s.AddPasskey(claimedEpoch, strings.Repeat("é", MaxPasskeyNameRunes), passkeyFor("three", 0).Credential, usedAt); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("unclaimed", func(t *testing.T) {
		t.Parallel()
		s := openAt(t, newDir(t))
		if _, err := s.AddPasskey(claimedEpoch, "Phone", passkeyFor("one", 0).Credential, usedAt); !errors.Is(err, ErrUnclaimed) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestUsePasskey(t *testing.T) {
	t.Parallel()
	dir := newDir(t)
	s := openAt(t, dir)
	claim(t, s)
	if err := s.UsePasskey(passkeyFor("two", 7).Credential, usedAt); err != nil {
		t.Fatal(err)
	}
	got := mustAccount(t, openAt(t, dir)).Passkeys[1]
	if got.Credential.Authenticator.SignCount != 7 || !got.LastUsedAt.Equal(usedAt) || got.Name != "laptop two" {
		t.Fatalf("used passkey = %+v", got)
	}
	if err := s.UsePasskey(passkeyFor("three", 1).Credential, usedAt); !errors.Is(err, ErrPasskeyUnknown) {
		t.Fatalf("unknown credential: got %v", err)
	}
}

func TestRenamePasskey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		id    string
		label string
		want  error
	}{
		{"renamed", passkeyID("one"), "Work laptop", nil},
		{"unknown id", passkeyID("three"), "Work laptop", ErrPasskeyUnknown},
		{"raw credential id is not the id", "one", "Work laptop", ErrPasskeyUnknown},
		{"invalid name", passkeyID("one"), "", ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := openAt(t, newDir(t))
			claim(t, s)
			if err := s.RenamePasskey(claimedEpoch, tc.id, tc.label); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			want := "laptop one"
			if tc.want == nil {
				want = tc.label
			}
			if got := mustAccount(t, s).Passkeys[0].Name; got != want {
				t.Fatalf("name = %q, want %q", got, want)
			}
		})
	}
}

func TestRemovePasskey(t *testing.T) {
	t.Parallel()
	s := openAt(t, newDir(t))
	claim(t, s)
	if err := s.RemovePasskey(claimedEpoch, passkeyID("three")); !errors.Is(err, ErrPasskeyUnknown) {
		t.Fatalf("unknown id: got %v", err)
	}
	for _, id := range []string{passkeyID("one"), passkeyID("two")} {
		if err := s.RemovePasskey(claimedEpoch, id); err != nil {
			t.Fatalf("remove %s: %v", id, err)
		}
	}
	acct := mustAccount(t, s)
	if len(acct.Passkeys) != 0 || acct.PasswordHash != testHash {
		t.Fatal("removing every passkey must leave the password")
	}
	if err := s.RemovePasskey(claimedEpoch, passkeyID("one")); !errors.Is(err, ErrPasskeyUnknown) {
		t.Fatalf("removed twice: got %v", err)
	}
}

// TestPasskeyChangesNeedTheirSession: once a new password or a recovery has
// moved the epoch, a passkey change asked for from an older session is refused.
func TestPasskeyChangesNeedTheirSession(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*Store) error{
		"new password": func(s *Store) error {
			return s.Update(func(a *Account) error { a.PasswordHash = secondHash; return nil })
		},
		"recovery": func(s *Store) error { return s.ResetPassword(testHash) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := openAt(t, newDir(t))
			claim(t, s)
			if err := end(s); err != nil {
				t.Fatal(err)
			}
			before := mustAccount(t, s)
			_, addErr := s.AddPasskey(claimedEpoch, "Phone", passkeyFor("three", 0).Credential, usedAt)
			for change, err := range map[string]error{
				"add":    addErr,
				"rename": s.RenamePasskey(claimedEpoch, passkeyID("one"), "Phone"),
				"remove": s.RemovePasskey(claimedEpoch, passkeyID("one")),
			} {
				if !errors.Is(err, ErrSessionEnded) {
					t.Errorf("%s: got %v, want ErrSessionEnded", change, err)
				}
			}
			if after := mustAccount(t, s); !reflect.DeepEqual(after, before) {
				t.Errorf("a refused change was stored: %+v", after)
			}
			if _, err := s.AddPasskey(before.Epoch, "Phone", passkeyFor("three", 0).Credential, usedAt); err != nil {
				t.Errorf("from a session in force: %v", err)
			}
		})
	}
}
