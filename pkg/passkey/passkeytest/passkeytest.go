// SPDX-License-Identifier: BUSL-1.1

// Package passkeytest is a platform authenticator in software, for tests that
// drive passkey ceremonies through
// [github.com/MustardSeedNetworks/roots/pkg/passkey.Service] without a browser.
//
// It is for tests only: its key lives in memory and it performs no user
// verification, it only claims to.
package passkeytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
)

// Authenticator is a platform authenticator in software: one P-256
// discoverable credential, user verification always performed, "none"
// attestation. It produces the JSON a browser posts to the finish routes.
type Authenticator struct {
	rpID   string
	origin string
	key    *ecdsa.PrivateKey
	id     []byte
	// Handle is the user handle the last registration was for.
	Handle []byte
	count  uint32
}

// New is an authenticator for the relying party rpID at origin.
func New(t testing.TB, rpID, origin string) *Authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, credentialIDBytes)
	_, _ = rand.Read(id)
	return &Authenticator{rpID: rpID, origin: origin, key: key, id: id}
}

const (
	// credentialIDBytes is the length of a credential ID; aaguidBytes of the
	// authenticator model ID, all zero here.
	credentialIDBytes = 16
	aaguidBytes       = 16

	flagUserPresent  = 0x01
	flagUserVerified = 0x04
	flagAttested     = 0x40
)

func (a *Authenticator) authenticatorData(t testing.TB, attested bool) []byte {
	t.Helper()
	rpHash := sha256.Sum256([]byte(a.rpID))
	flags := byte(flagUserPresent | flagUserVerified)
	if attested {
		flags |= flagAttested
	}
	data := append(rpHash[:], flags)
	data = binary.BigEndian.AppendUint32(data, a.count)
	if !attested {
		return data
	}
	point, err := a.key.PublicKey.Bytes() // 0x04 || X || Y
	if err != nil {
		t.Fatal(err)
	}
	cose, err := webauthncbor.Marshal(webauthncose.EC2PublicKeyData{
		KeyType: int64(webauthncose.EllipticKey), Algorithm: int64(webauthncose.AlgES256),
		Curve: int64(webauthncose.P256), XCoord: point[1:33], YCoord: point[33:],
	})
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, make([]byte, aaguidBytes)...)
	data = binary.BigEndian.AppendUint16(data, credentialIDBytes)
	data = append(data, a.id...)
	return append(data, cose...)
}

func (a *Authenticator) clientData(t testing.TB, ceremony, challenge string) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"type": ceremony, "challenge": challenge, "origin": a.origin, "crossOrigin": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Register answers navigator.credentials.create for the given options.
func (a *Authenticator) Register(t testing.TB, challenge string, userHandle []byte) []byte {
	t.Helper()
	a.Handle = userHandle
	object, err := webauthncbor.Marshal(map[string]any{
		"fmt": "none", "attStmt": map[string]any{}, "authData": a.authenticatorData(t, true),
	})
	if err != nil {
		t.Fatal(err)
	}
	return a.credentialJSON(t, map[string]any{
		"clientDataJSON":    b64(a.clientData(t, "webauthn.create", challenge)),
		"attestationObject": b64(object),
	})
}

// Assert answers navigator.credentials.get, signing under userHandle.
func (a *Authenticator) Assert(t testing.TB, challenge string, userHandle []byte) []byte {
	t.Helper()
	a.count++
	authData := a.authenticatorData(t, false)
	clientData := a.clientData(t, "webauthn.get", challenge)
	clientHash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(authData, clientHash[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return a.credentialJSON(t, map[string]any{
		"clientDataJSON":    b64(clientData),
		"authenticatorData": b64(authData),
		"signature":         b64(signature),
		"userHandle":        b64(userHandle),
	})
}

func (a *Authenticator) credentialJSON(t testing.TB, response map[string]any) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"id": b64(a.id), "rawId": b64(a.id), "type": "public-key", "response": response,
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func b64(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }
