// SPDX-License-Identifier: BUSL-1.1

// Windows trusts only SYSTEM and Administrators for a record, not the test
// runner's own account; the elevated path is exercised by the products'
// Windows installer jobs.

//go:build !windows

package truststore_test

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/truststore"
)

func acceptAll(*x509.Certificate) error { return nil }

func TestRecordRoundTrip(t *testing.T) {
	record := truststore.Record{Dir: filepath.Join(realTempDir(t), "trust")}
	if got, _, err := record.Read(acceptAll); len(got) != 0 || err != nil {
		t.Fatalf("Read() of no record = %d certificates, %v", len(got), err)
	}
	for _, want := range [][]*x509.Certificate{{fixtureCert(t)}, {fixtureCert(t), fixtureCert(t)}} {
		if err := record.Write(want); err != nil {
			t.Fatalf("Write: %v", err)
		}
		got, _, err := record.Read(acceptAll)
		if err != nil || !slices.EqualFunc(got, want, (*x509.Certificate).Equal) {
			t.Fatalf("Read() = %d certificates, %v; want the %d written", len(got), err, len(want))
		}
	}
	if err := record.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(record.Dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the emptied record directory is still there: %v", err)
	}
	if got, _, _ := record.Read(acceptAll); len(got) != 0 {
		t.Fatal("the record survived Remove")
	}
	if err := record.Remove(); err != nil {
		t.Fatalf("Remove of no record: %v", err)
	}
}

// One certificate the product refuses does not hide the others.
func TestRecordReturnsTheRefusedApart(t *testing.T) {
	record := truststore.Record{Dir: filepath.Join(realTempDir(t), "trust")}
	own, other := fixtureCert(t), fixtureCert(t)
	if err := record.Write([]*x509.Certificate{other, own}); err != nil {
		t.Fatal(err)
	}
	accepted, refused, err := record.Read(func(c *x509.Certificate) error {
		if c.Equal(own) {
			return nil
		}
		return errors.New("not ours")
	})
	if err != nil || len(accepted) != 1 || !accepted[0].Equal(own) || len(refused) != 1 || !refused[0].Equal(other) {
		t.Fatalf("Read() = %d accepted, %d refused, %v; want one each", len(accepted), len(refused), err)
	}
}

func fixtureCert(t *testing.T) *x509.Certificate {
	t.Helper()
	data, err := os.ReadFile(makeFixtureCert(t))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

// A record that is not a plain, private list of certificates is refused, so it
// can never aim an uninstall at a certificate of someone else's choosing, block
// it, or make it read without bound.
func TestRecordRefusals(t *testing.T) {
	cert := fixtureCert(t)
	pem := truststore.PEM(cert)
	tests := []struct {
		name  string
		plant func(t *testing.T, path string)
	}{
		{"not a certificate", func(t *testing.T, path string) { write(t, path, []byte("hello")) }},
		{"a certificate and something else", func(t *testing.T, path string) { write(t, path, append(bytes.Clone(pem), "hello"...)) }},
		{"larger than a record", func(t *testing.T, path string) {
			write(t, path, append(bytes.Clone(pem), bytes.Repeat([]byte(" "), 300<<10)...))
		}},
		{"a link", func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "elsewhere.crt")
			write(t, target, pem)
			if linkErr := os.Symlink(target, path); linkErr != nil {
				t.Skip("cannot create a link here:", linkErr)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record := truststore.Record{Dir: filepath.Join(realTempDir(t), "trust")}
			if err := record.Write([]*x509.Certificate{cert}); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(record.Dir, "trusted-root.crt")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			tt.plant(t, path)

			got, _, err := record.Read(acceptAll)
			if len(got) != 0 || !errors.Is(err, truststore.ErrRecordRefused) {
				t.Fatalf("Read() = %d certificates, %v; want ErrRecordRefused", len(got), err)
			}
		})
	}
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = root.WriteFile(filepath.Base(path), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// realTempDir is a temp directory with its links resolved: securedir refuses
// a link anywhere on a path, and macOS puts temp under the /var link.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
