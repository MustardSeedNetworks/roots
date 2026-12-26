// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package truststore_test

import (
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/truststore"
)

// A FIFO planted as the record must not block the uninstall that reads it.
func TestRecordRefusesAFIFO(t *testing.T) {
	record := truststore.Record{Dir: filepath.Join(realTempDir(t), "trust")}
	if err := record.Write([]*x509.Certificate{fixtureCert(t)}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(record.Dir, "trusted-root.crt")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}

	if got, _, readErr := record.Read(acceptAll); len(got) != 0 || !errors.Is(readErr, truststore.ErrRecordRefused) {
		t.Fatalf("Read() of a FIFO = %d certificates, %v; want ErrRecordRefused", len(got), readErr)
	}
}
