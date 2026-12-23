// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// entryMode is recorded on every entry. Restore never reads it: the product
// names each member's mode, so a header cannot ask for setuid or 0777.
const entryMode = 0o600

// archiveWriter is the gzipped tar both writers produce. Entries carry no
// modification time or owner, so two archives of the same members in the same
// order are byte-identical and an operator can tell a change from noise.
type archiveWriter struct {
	gz    *gzip.Writer
	tw    *tar.Writer
	names *nameSet
}

func newArchiveWriter(w io.Writer) *archiveWriter {
	// BestCompression is a valid level, so NewWriterLevel cannot fail.
	gz, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	return &archiveWriter{gz: gz, tw: tar.NewWriter(gz), names: newNameSet()}
}

func (a *archiveWriter) header(name string, size int64) error {
	if err := a.names.add(name); err != nil {
		return err
	}
	err := a.tw.WriteHeader(&tar.Header{
		Name: name, Mode: entryMode, Size: size, Typeflag: tar.TypeReg, Format: tar.FormatPAX,
	})
	if err != nil {
		return fmt.Errorf("supportbundle: write header %s: %w", name, err)
	}
	return nil
}

func (a *archiveWriter) add(name string, data []byte) error {
	if err := a.header(name, int64(len(data))); err != nil {
		return err
	}
	if _, err := a.tw.Write(data); err != nil {
		return fmt.Errorf("supportbundle: write %s: %w", name, err)
	}
	return nil
}

func (a *archiveWriter) close() error {
	if err := a.tw.Close(); err != nil {
		return fmt.Errorf("supportbundle: close tar: %w", err)
	}
	if err := a.gz.Close(); err != nil {
		return fmt.Errorf("supportbundle: close gzip: %w", err)
	}
	return nil
}

// Backup writes a product's state as an archive [Read] restores. It carries
// members exactly as they are, credentials included: a backup's job is to
// bring the state back.
type Backup struct{ a *archiveWriter }

// NewBackup returns a backup writing to w. Close it to finish the archive.
func NewBackup(w io.Writer) *Backup { return &Backup{newArchiveWriter(w)} }

// Add writes data as the member name: a manifest, or anything the product
// renders rather than copies.
func (b *Backup) Add(name string, data []byte) error { return b.a.add(name, data) }

// AddFile copies the regular file rel under dir as the member name. A link or
// any other non-regular file is refused rather than followed or skipped, and
// the file is opened through dir so it cannot lead outside it. An elevated
// administrator can back up a key that is kept from Administrators on Windows.
func (b *Backup) AddFile(name string, dir *os.Root, rel string) error {
	// Even inspecting such a key needs the privilege.
	if err := securedir.EnableBackupPrivileges(); err != nil {
		return err
	}
	info, err := dir.Lstat(rel)
	if err != nil {
		return fmt.Errorf("supportbundle: inspect %s: %w", rel, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("supportbundle: %s is not a regular file", rel)
	}
	file, err := securedir.OpenForBackup(dir, rel)
	if err != nil {
		return fmt.Errorf("supportbundle: open %s: %w", rel, err)
	}
	defer func() { _ = file.Close() }()
	// The name could have been swapped for a link between the Lstat and the
	// open; the open file has to be the one that was inspected.
	opened, err := file.Stat()
	if err != nil {
		return fmt.Errorf("supportbundle: inspect %s: %w", rel, err)
	}
	if !os.SameFile(info, opened) {
		return fmt.Errorf("supportbundle: %s changed while it was opened", rel)
	}
	if err = b.a.header(name, opened.Size()); err != nil {
		return err
	}
	if _, err = io.CopyN(b.a.tw, file, opened.Size()); err != nil {
		return fmt.Errorf("supportbundle: copy %s: %w", rel, err)
	}
	return nil
}

// Close finishes the archive. It does not close the underlying writer.
func (b *Backup) Close() error { return b.a.close() }

// Bundle writes a support bundle: diagnostics for someone outside the
// operator's organisation. Members are held until Close, then every one
// passes the redactor after every secret value the product reported is
// removed from it, so a value found while redacting a later member still
// leaves an earlier one, and a member the product forgot to redact
// structurally still leaves without its credentials. A bundle is text and
// small; it is built in memory.
type Bundle struct {
	w       io.Writer
	r       *redact.Redactor
	names   *nameSet
	members []bundleMember
	secrets []string
}

type bundleMember struct{ name, text string }

// NewBundle returns a bundle writing to w that scrubs every member with r. A
// nil r is the redactor with no extra names. Close it to write the archive.
func NewBundle(w io.Writer, r *redact.Redactor) *Bundle {
	if r == nil {
		r = redact.New(redact.Options{})
	}
	return &Bundle{w: w, r: r, names: newNameSet()}
}

// Add queues text as the member name. A product with structure to redact (a
// JSON document, a typed configuration) does that first and reports the
// values it removed with [Bundle.Secrets]; Close is the pass that catches
// what it missed.
func (b *Bundle) Add(name, text string) error {
	if err := b.names.add(name); err != nil {
		return err
	}
	b.members = append(b.members, bundleMember{name: name, text: text})
	return nil
}

// Secrets adds credential values to remove, wherever they appear and in every
// form that [redact.Encodings] knows, from every member, whether it was added
// before or after.
func (b *Bundle) Secrets(values ...string) { b.secrets = append(b.secrets, values...) }

// maxSecretFile is more than any file that is one secret holds.
const maxSecretFile = 64 << 10

// SecretFiles returns the content of each file that is a secret in itself, such
// as a setup code or a recovery token, for [Bundle.Secrets]. One that does not
// exist is skipped. The error names each one that could not be read, whose
// content a member may then still hold; the rest are returned with it.
func SecretFiles(paths ...string) ([]string, error) {
	var secrets []string
	var failed []error
	for _, path := range paths {
		content, err := readSecretFile(path)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		if text := strings.TrimSpace(content); text != "" {
			secrets = append(secrets, content, text, strings.ReplaceAll(text, "-", ""))
		}
	}
	return secrets, errors.Join(failed...)
}

func readSecretFile(path string) (string, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("supportbundle: inspect secret file: %w", err)
	case !info.Mode().IsRegular() || info.Size() > maxSecretFile:
		return "", fmt.Errorf("supportbundle: %s is not a file with a secret", path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("supportbundle: read secret file: %w", err)
	}
	return string(content), nil
}

// Close scrubs every member, a JSON document value by value, and writes the archive in the order the members
// were added. It does not close the underlying writer.
func (b *Bundle) Close() error {
	var secrets []string
	for _, secret := range b.secrets {
		secrets = append(secrets, redact.Encodings(secret)...)
	}
	a := newArchiveWriter(b.w)
	for _, m := range b.members {
		if err := a.add(m.name, []byte(b.r.Document(m.text, secrets))); err != nil {
			return err
		}
	}
	return a.close()
}
