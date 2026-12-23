// SPDX-License-Identifier: BUSL-1.1

package credstore

import (
	"bytes"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/webauthn"
)

// MaxPasskeyNameRunes bounds the name an operator gives a passkey.
const MaxPasskeyNameRunes = 64

// ErrPasskeyUnknown means the account holds no passkey with that ID or user
// handle. A product answers it as not found on its passkey routes and as an
// unknown credential on sign-in.
var ErrPasskeyUnknown = errors.New("credstore: unknown passkey")

// ID is the passkey's stable identifier: the credential ID, base64url without
// padding. It is what the account settings page lists, renames and removes
// by, and it never changes for the life of the passkey.
func (p Passkey) ID() string {
	return base64.RawURLEncoding.EncodeToString(p.Credential.ID)
}

func validPasskeyName(name string) bool {
	return validText(name) && utf8.RuneCountInString(name) <= MaxPasskeyNameRunes
}

// passkeyUser is the account as go-webauthn sees it, a snapshot taken for one
// ceremony.
type passkeyUser struct {
	handle      []byte
	name        string
	credentials []webauthn.Credential
}

func (u *passkeyUser) WebAuthnID() []byte                         { return u.handle }
func (u *passkeyUser) WebAuthnName() string                       { return u.name }
func (u *passkeyUser) WebAuthnDisplayName() string                { return u.name }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// WebAuthnUser is the account as a relying party sees it: the store's opaque
// user handle, never the username, and every enrolled credential, which
// registration sends as excludeCredentials.
func (a Account) WebAuthnUser() webauthn.User {
	user := &passkeyUser{
		handle:      bytes.Clone(a.UserHandle),
		name:        a.Username,
		credentials: make([]webauthn.Credential, 0, len(a.Passkeys)),
	}
	for _, p := range a.Passkeys {
		user.credentials = append(user.credentials, p.Credential)
	}
	return user
}

// PasskeyUser returns the account as a relying party sees it, for a
// registration ceremony.
func (s *Store) PasskeyUser() (webauthn.User, error) {
	acct, err := s.Account()
	if err != nil {
		return nil, err
	}
	return acct.WebAuthnUser(), nil
}

// ResolvePasskey is the discoverable sign-in handler; pass the method value
// to passkey.Service.FinishLogin. It admits an assertion only when the user
// handle is the account's and the credential is one it holds.
func (s *Store) ResolvePasskey(rawID, userHandle []byte) (webauthn.User, error) {
	acct, err := s.Account()
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(userHandle, acct.UserHandle) != 1 ||
		!slices.ContainsFunc(acct.Passkeys, func(p Passkey) bool { return bytes.Equal(p.Credential.ID, rawID) }) {
		return nil, ErrPasskeyUnknown
	}
	return acct.WebAuthnUser(), nil
}

// InSession is ErrSessionEnded when the account's epoch is no longer the one a
// session was issued under. Called first in an [Store.Update], it lets a
// session change the account only while it is in force: the epoch cannot move
// between the check and the write.
func (a *Account) InSession(epoch uint64) error {
	if a.Epoch != epoch {
		return ErrSessionEnded
	}
	return nil
}

// AddPasskey stores a credential that a registration ceremony verified, under
// the name the operator gave it. A credential the account already holds is
// refused: the authenticator was told to exclude it. Here, in RenamePasskey and
// in RemovePasskey, epoch is that of the session that asks (session.Claims),
// and the change is ErrSessionEnded once the account's has moved on.
func (s *Store) AddPasskey(
	epoch uint64, name string, credential webauthn.Credential, now time.Time,
) (Passkey, error) {
	added := Passkey{Name: name, CreatedAt: now, Credential: credential}
	err := s.Update(func(a *Account) error {
		if a.PasswordHash == "" {
			return ErrUnclaimed
		}
		if err := a.InSession(epoch); err != nil {
			return err
		}
		if _, found := passkeyIndex(a.Passkeys, added.ID()); found {
			return fmt.Errorf("%w: duplicate passkey", ErrInvalid)
		}
		a.Passkeys = append(a.Passkeys, added)
		return nil
	})
	if err != nil {
		return Passkey{}, err
	}
	return added, nil
}

// UsePasskey records a sign-in: the credential a login ceremony returned,
// with its new sign counter and flags, replaces the stored one, and the
// passkey's last use moves to now.
func (s *Store) UsePasskey(credential webauthn.Credential, now time.Time) error {
	id := base64.RawURLEncoding.EncodeToString(credential.ID)
	return s.Update(func(a *Account) error {
		i, found := passkeyIndex(a.Passkeys, id)
		if !found {
			return ErrPasskeyUnknown
		}
		a.Passkeys[i].Credential, a.Passkeys[i].LastUsedAt = credential, now
		return nil
	})
}

// RenamePasskey changes the name of the passkey with the given ID.
func (s *Store) RenamePasskey(epoch uint64, id, name string) error {
	return s.Update(func(a *Account) error {
		if err := a.InSession(epoch); err != nil {
			return err
		}
		i, found := passkeyIndex(a.Passkeys, id)
		if !found {
			return ErrPasskeyUnknown
		}
		a.Passkeys[i].Name = name
		return nil
	})
}

// RemovePasskey deletes the passkey with the given ID. Removing the last one
// is allowed: the password always remains a way in.
func (s *Store) RemovePasskey(epoch uint64, id string) error {
	return s.Update(func(a *Account) error {
		if err := a.InSession(epoch); err != nil {
			return err
		}
		i, found := passkeyIndex(a.Passkeys, id)
		if !found {
			return ErrPasskeyUnknown
		}
		a.Passkeys = slices.Delete(a.Passkeys, i, i+1)
		return nil
	})
}

func passkeyIndex(passkeys []Passkey, id string) (int, bool) {
	i := slices.IndexFunc(passkeys, func(p Passkey) bool { return p.ID() == id })
	return i, i >= 0
}
