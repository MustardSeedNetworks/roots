// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// recordFileName is the copy of the certificate install-ca trusted.
const recordFileName = "trusted-root.crt"

// maxRecordBytes bounds what a record read takes in: a certificate is a few
// kilobytes, and a record that is not one must not stall or bloat the
// uninstall that reads it.
const maxRecordBytes = 64 << 10

// Record remembers the certificate a product's install-ca put in the trust
// store, so uninstall removes what was trusted rather than what the daemon
// serves now. A daemon replaces its pair (expiry, or a CA from before name
// constraints), and the old root would otherwise stay trusted.
//
// The record lives in a directory only root can write (SYSTEM and
// Administrators on Windows), never beside the certificate: the certificate
// directory belongs to the service account, which must not be able to aim
// root's uninstall at a certificate of its choosing.
type Record struct {
	// Dir is the record's directory; [RecordDir] gives the fleet convention.
	Dir string
}

// RecordDir is the root-only directory a product keeps its trust record in:
// /Library/Application Support/<Darwin>/trust on macOS, /var/lib/<Linux>-trust
// on Linux and %ProgramData%\<Windows>\trust on Windows. Empty when the
// product names nothing for this OS.
func RecordDir(names httpserver.ServiceDirNames) string {
	switch runtime.GOOS {
	case "darwin":
		if names.Darwin != "" {
			return path.Join("/Library/Application Support", names.Darwin, "trust")
		}
	case "linux":
		if names.Linux != "" {
			return path.Join("/var/lib", names.Linux+"-trust")
		}
	case "windows":
		if dirs := httpserver.ServiceCertDirs(names); len(dirs) > 0 {
			return filepath.Join(filepath.Dir(dirs[0]), "trust")
		}
	}
	return ""
}

// ErrRecordRefused marks a record that exists but is not a certificate the
// caller's check accepts. Nothing is removed on its say-so.
var ErrRecordRefused = errors.New("trust record refused")

// Read returns the recorded certificate, or found false when there is none.
// The file is opened without following a link and judged through the handle
// it is read from (regular file, root-owned, nobody else able to write it),
// read up to a certificate's size, and parsed. accept is the product's own
// test that this is its certificate (subject, name constraints); a record it
// refuses is an error wrapping [ErrRecordRefused].
func (r Record) Read(accept func(*x509.Certificate) error) (pem []byte, cert *x509.Certificate, found bool, err error) {
	if r.Dir == "" {
		return nil, nil, false, nil
	}
	file, err := securedir.OpenFile(filepath.Join(r.Dir, recordFileName), os.O_RDONLY, securedir.Options{})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("%w: %w", ErrRecordRefused, err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxRecordBytes+1))
	if err != nil {
		return nil, nil, false, fmt.Errorf("read trust record: %w", err)
	}
	if len(data) > maxRecordBytes {
		return nil, nil, false, fmt.Errorf("%w: %s is larger than a certificate", ErrRecordRefused, file.Name())
	}
	cd, err := parseCert(data)
	if err != nil {
		return nil, nil, false, fmt.Errorf("%w: %w", ErrRecordRefused, err)
	}
	if err = accept(cd.cert); err != nil {
		return nil, nil, false, fmt.Errorf("%w: %w", ErrRecordRefused, err)
	}
	return cd.pem, cd.cert, true, nil
}

// Write records pem as the trusted certificate, creating the directory
// private to root if it is missing.
func (r Record) Write(pem []byte) error {
	if r.Dir == "" {
		return nil
	}
	if err := securedir.Ensure(r.Dir, securedir.Options{}); err != nil {
		return fmt.Errorf("secure trust record directory: %w", err)
	}
	return securedir.WriteFile(filepath.Join(r.Dir, recordFileName), pem, securedir.Options{})
}

// Remove deletes the record, and its directory once that is empty; a missing
// one is not an error.
func (r Record) Remove() error {
	if r.Dir == "" {
		return nil
	}
	if err := securedir.Verify(r.Dir, securedir.Options{}); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%w: %w", ErrRecordRefused, err)
	}
	if err := os.Remove(filepath.Join(r.Dir, recordFileName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Best effort: a directory that also holds another account's record stays.
	_ = os.Remove(r.Dir)
	return nil
}
