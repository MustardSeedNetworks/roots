// SPDX-License-Identifier: BUSL-1.1

package credstore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// previous holds a store that the previous release wrote, and a program built
// from that release's own code (its go.mod names the tag).
const previous = "testdata/previous"

// fillStore puts something in every field a store has.
func fillStore(t *testing.T, s *Store) {
	t.Helper()
	created := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	credential := webauthn.Credential{
		ID: []byte("passkey-of-nobody"), PublicKey: []byte("public key"), AttestationType: "none",
		Transport:     []protocol.AuthenticatorTransport{protocol.Internal},
		Flags:         webauthn.NewCredentialFlags(protocol.FlagUserPresent | protocol.FlagUserVerified | protocol.FlagBackupEligible),
		Authenticator: webauthn.Authenticator{AAGUID: make([]byte, 16), SignCount: 1},
	}
	steps := []func() error{
		func() error { return s.Claim("admin", "$argon2id$not-a-real-hash") },
		func() error { return s.Update(func(a *Account) error { a.TOTPSecret = "TOTP-OF-NOBODY"; return nil }) },
		func() error { _, err := s.AddPasskey(claimedEpoch, "laptop", credential, created); return err },
		func() error {
			credential.Authenticator.SignCount = 2
			return s.UsePasskey(credential, created.Add(time.Hour))
		},
	}
	for i, step := range steps {
		if err := step(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
}

// previousStore opens a copy of what the previous release wrote.
func previousStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := newDir(t)
	s := openAt(t, dir) // makes the directory with the access the store asks for
	// *.key is ignored by git, so neither file has the name the store gives it.
	for name, saved := range map[string]string{keyName: "key.json", sealedName: "store.sealed"} {
		data, err := os.ReadFile(filepath.Join(previous, saved))
		if err != nil {
			t.Fatal(err)
		}
		if err = s.write(filepath.Join(s.dir, name), data, s.trust); err != nil {
			t.Fatal(err)
		}
	}
	return openAt(t, dir), dir
}

func TestAStoreOfThePreviousReleaseIsRead(t *testing.T) {
	old, _ := previousStore(t)
	want := openAt(t, newDir(t))
	fillStore(t, want)

	if got := string(old.plain); got != withHandleOf(t, want.plain, old.plain) {
		t.Errorf("the previous release's record is read as\n%s\nwant\n%s", got, want.plain)
	}
	if err := old.ResetPassword(secondHash); err != nil {
		t.Errorf("the store cannot be changed: %v", err)
	}
}

// A rollback leaves the store as it is (update.Product.KeepOnRollback), so the
// previous release then reads what this one wrote. It refuses a field it does not
// know, and starts with no sign-in at all. A change that fails here has to carry
// the store over instead (docs/adr/0009).
//
// This compares the format alone. A release that seals in a new way under the
// same version, and still reads the old one, fails only in
// TestThePreviousReleasesCodeReadsThisStore.
func TestThePreviousReleaseReadsThisStore(t *testing.T) {
	old, oldDir := previousStore(t)
	dir := newDir(t)
	now := openAt(t, dir)
	fillStore(t, now)

	if got, want := shapeOf(t, now.plain), shapeOf(t, old.plain); !maps.Equal(got, want) {
		t.Errorf("the record's fields are %v,\nand the previous release knows %v", keys(got), keys(want))
	}
	files := map[string][2][]byte{}
	for _, name := range []string{keyName, sealedName} {
		for i, dir := range []string{now.dir, oldDir} {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			both := files[name]
			both[i] = data
			files[name] = both
		}
	}
	if got, want := shapeOf(t, files[keyName][0]), shapeOf(t, files[keyName][1]); !maps.Equal(got, want) {
		t.Errorf("the key file's fields are %v,\nand the previous release knows %v", keys(got), keys(want))
	}
	header := len(sealTag) + 1 // the tag and the version
	if got, want := files[sealedName][0][:header], files[sealedName][1][:header]; !slices.Equal(got, want) {
		t.Errorf("the sealed file starts with %q, and the previous release's with %q", got, want)
	}
}

// withHandleOf is record with the random user handle of other.
func withHandleOf(t *testing.T, record, other []byte) string {
	t.Helper()
	var rec, from recordJSON
	if err := json.Unmarshal(record, &rec); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(other, &from); err != nil {
		t.Fatal(err)
	}
	rec.UserHandle = from.UserHandle
	out, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// shapeOf maps the path of every field in a JSON document to its kind, and those
// that say which format it is to their value.
func shapeOf(t *testing.T, document []byte) map[string]string {
	t.Helper()
	var value any
	if err := json.Unmarshal(document, &value); err != nil {
		t.Fatal(err)
	}
	shape := map[string]string{}
	var walk func(path string, value any)
	walk = func(path string, value any) {
		switch v := value.(type) {
		case map[string]any:
			for name, field := range v {
				walk(path+"/"+name, field)
			}
		case []any:
			for _, item := range v {
				walk(path+"[]", item)
			}
		case string:
			shape[path] = "string"
		case bool:
			shape[path] = "bool"
		case float64:
			shape[path] = "number"
			if path == "/schema" || path == "/version" {
				shape[path] = fmt.Sprint(v)
			}
		default:
			shape[path] = "null"
		}
	}
	walk("", value)
	return shape
}

func keys(shape map[string]string) []string { return slices.Sorted(maps.Keys(shape)) }

// CI runs this one: it builds the previous release, which it has to download.
func TestThePreviousReleasesCodeReadsThisStore(t *testing.T) {
	if os.Getenv("ROOTS_PREVIOUS_RELEASE") == "" {
		t.Skip("set ROOTS_PREVIOUS_RELEASE=1 to build the previous release")
	}
	s := openAt(t, newDir(t))
	fillStore(t, s)
	if err := s.RotateKey(); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), "go", "run", ".", "read", s.dir)
	cmd.Dir = previous
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	var said bytes.Buffer // go names what it downloads there too
	cmd.Stderr = &said
	out, err := cmd.Output()
	want := "admin $argon2id$not-a-real-hash TOTP-OF-NOBODY 32\n" +
		"laptop 2026-12-01T09:00:00Z 2026-12-01T10:00:00Z passkey-of-nobody 2\n"
	if err != nil || string(out) != want {
		t.Errorf("the previous release finds\n%s(%v)\nwant\n%s\nand it said\n%s", out, err, want, said.String())
	}
}
