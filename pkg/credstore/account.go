// SPDX-License-Identifier: BUSL-1.1

package credstore

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/MustardSeedNetworks/roots/pkg/passkey"
)

// maxRecordBytes bounds the decoded record, matching the passkey ceremony
// input budget for one local principal.
const maxRecordBytes = 1 << 20

const (
	userHandleBytes = 32
	maxTOTPBytes    = 256
	recordSchema    = 1
)

// Account is the one principal a product keeps in a Store.
type Account struct {
	Username string

	// PasswordHash is a PHC string from pkg/password. The store keeps it as
	// opaque text; the password package owns its validation.
	PasswordHash string

	// UserHandle is the WebAuthn user handle. The store generates it when the
	// account is created and never lets a caller change it.
	UserHandle []byte

	// TOTPSecret is the base32 secret of a verified enrolment, empty when none.
	TOTPSecret string

	Passkeys []Passkey

	// Epoch starts at 1 and is incremented by the store when the password hash
	// changes and on recovery. The store alone manages it.
	Epoch uint64
}

// Passkey is one enrolled credential with its product metadata.
type Passkey struct {
	Name      string
	CreatedAt time.Time
	// LastUsedAt is the last sign-in with the passkey, zero until the first.
	LastUsedAt time.Time
	Credential webauthn.Credential
}

// recordJSON is the plaintext inside the sealed file.
type recordJSON struct {
	Schema       int          `json:"schema"`
	Username     string       `json:"username"`
	PasswordHash string       `json:"passwordHash"`
	UserHandle   []byte       `json:"userHandle"`
	TOTPSecret   string       `json:"totpSecret,omitempty"`
	Epoch        uint64       `json:"epoch"`
	Passkeys     []passkeyRec `json:"passkeys"`
}

type passkeyRec struct {
	Name       string          `json:"name"`
	CreatedAt  time.Time       `json:"createdAt"`
	LastUsedAt time.Time       `json:"lastUsedAt,omitzero"`
	Credential json.RawMessage `json:"credential"`
}

func newUserHandle() ([]byte, error) {
	handle := make([]byte, userHandleBytes)
	if _, err := rand.Read(handle); err != nil {
		return nil, fmt.Errorf("credstore: generate user handle: %w", err)
	}
	return handle, nil
}

func validText(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.ValidString(s)
}

func (a Account) validate() error {
	switch {
	case !validText(a.Username):
		return fmt.Errorf("%w: username", ErrInvalid)
	case !validText(a.PasswordHash):
		return fmt.Errorf("%w: password hash", ErrInvalid)
	case len(a.UserHandle) != userHandleBytes || bytes.Equal(a.UserHandle, make([]byte, userHandleBytes)):
		return fmt.Errorf("%w: user handle", ErrInvalid)
	case a.Epoch == 0:
		return fmt.Errorf("%w: epoch", ErrInvalid)
	case a.TOTPSecret != "" && (!validText(a.TOTPSecret) || len(a.TOTPSecret) > maxTOTPBytes):
		return fmt.Errorf("%w: TOTP secret", ErrInvalid)
	}
	seen := make(map[string]bool, len(a.Passkeys))
	for _, p := range a.Passkeys {
		id := string(p.Credential.ID)
		switch {
		case !validPasskeyName(p.Name):
			return fmt.Errorf("%w: passkey name", ErrInvalid)
		case p.CreatedAt.IsZero():
			return fmt.Errorf("%w: passkey creation time", ErrInvalid)
		case len(p.Credential.ID) == 0 || len(p.Credential.PublicKey) == 0:
			return fmt.Errorf("%w: passkey credential", ErrInvalid)
		case seen[id]:
			return fmt.Errorf("%w: duplicate passkey", ErrInvalid)
		}
		seen[id] = true
	}
	return nil
}

func (a Account) encode() ([]byte, error) {
	if err := a.validate(); err != nil {
		return nil, err
	}
	rec := recordJSON{
		Schema:       recordSchema,
		Username:     a.Username,
		PasswordHash: a.PasswordHash,
		UserHandle:   a.UserHandle,
		TOTPSecret:   a.TOTPSecret,
		Epoch:        a.Epoch,
		Passkeys:     make([]passkeyRec, 0, len(a.Passkeys)),
	}
	for _, p := range a.Passkeys {
		cred, err := passkey.MarshalCredential(p.Credential)
		if err != nil {
			return nil, fmt.Errorf("%w: passkey credential: %w", ErrInvalid, err)
		}
		rec.Passkeys = append(rec.Passkeys, passkeyRec{
			Name: p.Name, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt, Credential: cred,
		})
	}
	out, err := json.Marshal(rec)
	if err != nil || len(out) > maxRecordBytes {
		return nil, fmt.Errorf("%w: record too large", ErrInvalid)
	}
	return out, nil
}

// decodeAccount parses plaintext that authenticated, so a failure here means
// a bug or a schema this version does not know, never an attacker; it is
// still refused, not repaired.
func decodeAccount(plain []byte) (Account, error) {
	if len(plain) > maxRecordBytes || !utf8.Valid(plain) {
		return Account{}, fmt.Errorf("%w: record", ErrCorrupt)
	}
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.DisallowUnknownFields()
	var rec recordJSON
	if err := dec.Decode(&rec); err != nil {
		return Account{}, fmt.Errorf("%w: record: %w", ErrCorrupt, err)
	}
	if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return Account{}, fmt.Errorf("%w: trailing data in record", ErrCorrupt)
	}
	if rec.Schema != recordSchema {
		return Account{}, fmt.Errorf("%w: record schema %d", ErrCorrupt, rec.Schema)
	}
	acct := Account{
		Username:     rec.Username,
		PasswordHash: rec.PasswordHash,
		UserHandle:   rec.UserHandle,
		TOTPSecret:   rec.TOTPSecret,
		Epoch:        rec.Epoch,
	}
	for _, p := range rec.Passkeys {
		cred, err := passkey.UnmarshalCredential(p.Credential)
		if err != nil {
			return Account{}, fmt.Errorf("%w: passkey credential: %w", ErrCorrupt, err)
		}
		acct.Passkeys = append(acct.Passkeys, Passkey{
			Name: p.Name, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt, Credential: cred,
		})
	}
	if err := acct.validate(); err != nil {
		return Account{}, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	return acct, nil
}

// clone deep-copies through the record codec, so a field the WebAuthn library
// adds later is copied without this file knowing about it.
func (a Account) clone() (Account, error) {
	plain, err := a.encode()
	if err != nil {
		return Account{}, err
	}
	return decodeAccount(plain)
}
