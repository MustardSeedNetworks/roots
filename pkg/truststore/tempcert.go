// SPDX-License-Identifier: BUSL-1.1

//go:build darwin

package truststore

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

const tempCertName = "ca.crt"

// withTempCert gives fn the path of a file holding exactly pem, in a private
// directory that is removed afterwards. `security` takes a path, and this way it
// installs the bytes that were fingerprinted, not whatever the original file
// holds by then.
func withTempCert(pem []byte, fn func(path string) error) error {
	dir, err := os.MkdirTemp("", "truststore-")
	if err != nil {
		return fmt.Errorf("create temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	root, err := opendir.Folder(dir)
	if err != nil {
		return fmt.Errorf("open temporary directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	const mode os.FileMode = 0o600
	if err = root.WriteFile(tempCertName, pem, mode); err != nil {
		return fmt.Errorf("write temporary certificate: %w", err)
	}
	return fn(filepath.Join(dir, tempCertName))
}
