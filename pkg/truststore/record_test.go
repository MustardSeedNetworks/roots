// SPDX-License-Identifier: BUSL-1.1

// Windows trusts only SYSTEM and Administrators for a record, not the test
// runner's own account; the elevated path is exercised by the products'
// Windows installer jobs.

//go:build !windows

package truststore_test

import (
	"bytes"
	"crypto/x509"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/truststore"
)

func acceptAll(*x509.Certificate) error { return nil }

func TestRecordRoundTrip(t *testing.T) {
	record := truststore.Record{Dir: filepath.Join(realTempDir(t), "trust")}
	if _, _, found, err := record.Read(acceptAll); found || err != nil {
		t.Fatalf("Read() of no record = found %v, %v", found, err)
	}
	want, err := os.ReadFile(makeFixtureCert(t))
	if err != nil {
		t.Fatal(err)
	}

	if err = record.Write(want); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, cert, found, err := record.Read(acceptAll)
	if err != nil || !found || !bytes.Equal(got, want) || cert.Subject.CommonName != "truststore-test" {
		t.Fatalf("Read() = %q, %v, %v, %v", got, cert, found, err)
	}
	if err = record.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err = os.Stat(record.Dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the emptied record directory is still there: %v", err)
	}
	if _, _, found, _ = record.Read(acceptAll); found {
		t.Fatal("the record survived Remove")
	}
	if err = record.Remove(); err != nil {
		t.Fatalf("Remove of no record: %v", err)
	}
}

// A record that is not a plain, private certificate the product accepts is
// refused, so it can never aim an uninstall at a certificate of someone
// else's choosing, block it, or make it read without bound.
func TestRecordRefusals(t *testing.T) {
	pem, err := os.ReadFile(makeFixtureCert(t))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		plant  func(t *testing.T, path string)
		accept func(*x509.Certificate) error
	}{
		{"a certificate the product does not accept", func(t *testing.T, path string) { write(t, path, pem) },
			func(*x509.Certificate) error { return errors.New("not ours") }},
		{"not a certificate", func(t *testing.T, path string) { write(t, path, []byte("hello")) }, acceptAll},
		{"larger than a certificate", func(t *testing.T, path string) {
			write(t, path, append(bytes.Clone(pem), bytes.Repeat([]byte(" "), 70<<10)...))
		}, acceptAll},
		{"a link", func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "elsewhere.crt")
			write(t, target, pem)
			if linkErr := os.Symlink(target, path); linkErr != nil {
				t.Skip("cannot create a link here:", linkErr)
			}
		}, acceptAll},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record := truststore.Record{Dir: filepath.Join(realTempDir(t), "trust")}
			if err := record.Write(pem); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(record.Dir, "trusted-root.crt")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			tt.plant(t, path)

			_, _, found, err := record.Read(tt.accept)
			if found || !errors.Is(err, truststore.ErrRecordRefused) {
				t.Fatalf("Read() = found %v, %v; want ErrRecordRefused", found, err)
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
