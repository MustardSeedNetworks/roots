// SPDX-License-Identifier: BUSL-1.1

//go:build darwin

package truststore

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWithTempCert(t *testing.T) {
	t.Parallel()
	cd := newCertData(t)
	var seen string
	err := withTempCert(cd.pem, func(path string) error {
		seen = path
		got, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if !bytes.Equal(got, cd.pem) {
			t.Errorf("temporary file holds %q, want exactly the canonical PEM", got)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("withTempCert: %v", err)
	}
	if _, statErr := os.Stat(seen); !os.IsNotExist(statErr) {
		t.Errorf("temporary file %s outlived the call: %v", seen, statErr)
	}
	if _, statErr := os.Stat(filepath.Dir(seen)); !os.IsNotExist(statErr) {
		t.Errorf("temporary directory outlived the call: %v", statErr)
	}
}
