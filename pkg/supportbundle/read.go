// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
)

// Limits bound what [Read] will expand, so a crafted archive cannot fill the
// disk or hold the restore in a loop. Every field must be positive: there is
// no unlimited.
type Limits struct {
	// Entries is the most entries an archive may hold.
	Entries int
	// EntryBytes is the largest a single entry may be.
	EntryBytes int64
	// TotalBytes is the most all entries together may hold.
	TotalBytes int64
}

func (l Limits) check() error {
	if l.Entries <= 0 || l.EntryBytes <= 0 || l.TotalBytes <= 0 {
		return fmt.Errorf("supportbundle: limits %+v must all be positive", l)
	}
	return nil
}

// entryOverhead is the decompressed room allowed per entry beyond its data:
// the 512-byte header and up to 511 bytes of padding, plus PAX or long-name
// records far larger than any name [checkName] admits produces.
const entryOverhead = 64 << 10

// trailerAllowance covers the end-of-archive blocks and the record padding
// other tar writers add after them.
const trailerAllowance = 1 << 20

func (l Limits) expandedBytes() int64 {
	return l.TotalBytes + int64(l.Entries+1)*entryOverhead + trailerAllowance
}

// cappedReader refuses to yield more than left bytes.
type cappedReader struct {
	r    io.Reader
	left int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, fmt.Errorf("%w: expands past its limits", ErrArchive)
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}

// Entry is one archive member as [Read] hands it to the product.
type Entry struct {
	// Name is the member's checked, slash-separated name.
	Name string
	// Size is the member's length in bytes, within the caller's limits.
	Size int64
	// Body yields exactly Size bytes, or an error if the archive ends early.
	Body io.Reader
}

// Read checks each entry of the gzipped tar r against the rules in the
// package documentation and against lim, then passes it to fn, in archive
// order. fn decides what the member is: a manifest to read, a file to stage
// with [Replacement.Write], or, by returning an error wrapping [ErrArchive], a member
// the product never writes. The first error stops the read.
//
// Read itself writes nothing, so a product that stages through a [Replacement] and
// commits only after Read returns nil changes nothing live for an archive
// that is refused partway through or ends early.
func Read(r io.Reader, lim Limits, fn func(Entry) error) error {
	if err := lim.check(); err != nil {
		return err
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("%w: not a gzip archive: %w", ErrArchive, err)
	}
	defer func() { _ = gz.Close() }()

	// The caps below count member bytes; this one counts every decompressed
	// byte, so metadata records tar consumes inside Next (PAX, GNU long
	// names) and trailing padding cannot expand without bound either.
	expanded := &cappedReader{r: gz, left: lim.expandedBytes()}
	names := newNameSet()
	var total int64
	tr := tar.NewReader(expanded)
	for count := 0; ; count++ {
		header, nextErr := tr.Next()
		if errors.Is(nextErr, io.EOF) {
			// Reading gzip to its end is what checks its CRC and length, so
			// a corrupted or cut-off archive is refused rather than restored.
			if _, err := io.Copy(io.Discard, expanded); err != nil {
				return fmt.Errorf("%w: %w", ErrArchive, err)
			}
			return nil
		}
		if nextErr != nil {
			return fmt.Errorf("%w: %w", ErrArchive, nextErr)
		}
		if count >= lim.Entries {
			return fmt.Errorf("%w: more than %d entries", ErrArchive, lim.Entries)
		}
		if header.Typeflag != tar.TypeReg {
			return fmt.Errorf("%w: %q is type %q, not a regular file", ErrArchive, header.Name, header.Typeflag)
		}
		if err = names.add(header.Name); err != nil {
			return err
		}
		if header.Size < 0 || header.Size > lim.EntryBytes {
			return fmt.Errorf("%w: %q is %d bytes, over %d", ErrArchive, header.Name, header.Size, lim.EntryBytes)
		}
		if total += header.Size; total > lim.TotalBytes {
			return fmt.Errorf("%w: entries exceed %d bytes", ErrArchive, lim.TotalBytes)
		}
		body := &entryBody{r: tr, name: header.Name, left: header.Size}
		if err = fn(Entry{Name: header.Name, Size: header.Size, Body: body}); err != nil {
			return err
		}
	}
}

// entryBody reports a member that ends before its declared size as an
// archive fault rather than a plain short read.
type entryBody struct {
	r    io.Reader
	name string
	left int64
}

func (b *entryBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	switch {
	case errors.Is(err, io.EOF) && b.left > 0:
		return n, fmt.Errorf("%w: %q ends early", ErrArchive, b.name)
	case err != nil && !errors.Is(err, io.EOF):
		return n, fmt.Errorf("%w: %q: %w", ErrArchive, b.name, err)
	}
	return n, nil
}
