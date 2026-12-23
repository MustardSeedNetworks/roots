// SPDX-License-Identifier: BUSL-1.1

// Command previous works on a credential store with the code of the previous
// release, the one go.mod names.
//
//	go run . read <store>    prints what that release finds in it
//	go run . write <store>   makes the store kept here, with a key that is no secret
package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/credstore"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: previous read|write <store>")
	}
	trust, err := credstore.ProcessTrust()
	if err != nil {
		return err
	}
	if args[0] == "write" {
		rand.Reader = ones{}
	}
	store, err := credstore.Open(args[1], credstore.Options{Trust: trust})
	if err != nil {
		return err
	}
	if args[0] == "write" {
		return fill(store)
	}
	account, err := store.Account()
	if err != nil {
		return err
	}
	fmt.Println(account.Username, account.PasswordHash, account.TOTPSecret, len(account.UserHandle))
	for _, p := range account.Passkeys {
		fmt.Println(p.Name, p.CreatedAt.Format(time.RFC3339), p.LastUsedAt.Format(time.RFC3339),
			string(p.Credential.ID), p.Credential.Authenticator.SignCount)
	}
	return nil
}

// ones stands in for random bytes.
type ones struct{}

func (ones) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = 1
	}
	return len(b), nil
}

// fill does what fillStore in format_test.go does.
func fill(store *credstore.Store) error {
	created := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	credential := webauthn.Credential{
		ID: []byte("passkey-of-nobody"), PublicKey: []byte("public key"), AttestationType: "none",
		Transport:     []protocol.AuthenticatorTransport{protocol.Internal},
		Flags:         webauthn.NewCredentialFlags(protocol.FlagUserPresent | protocol.FlagUserVerified | protocol.FlagBackupEligible),
		Authenticator: webauthn.Authenticator{AAGUID: make([]byte, 16), SignCount: 1},
	}
	if err := store.Claim("admin", "$argon2id$not-a-real-hash"); err != nil {
		return err
	}
	if err := store.Update(func(a *credstore.Account) error { a.TOTPSecret = "TOTP-OF-NOBODY"; return nil }); err != nil {
		return err
	}
	if _, err := store.AddPasskey("laptop", credential, created); err != nil {
		return err
	}
	credential.Authenticator.SignCount = 2
	return store.UsePasskey(credential, created.Add(time.Hour))
}
