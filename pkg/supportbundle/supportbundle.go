// SPDX-License-Identifier: BUSL-1.1

// Package supportbundle writes and restores the gzipped tar archives a product
// hands to an operator: a backup of its state, which [Read] and [Replacement] put
// back, and a support bundle, whose every member passes the redactor on the
// way in.
//
// The package is the mechanism. What a backup or bundle carries, where each
// member lands on restore, its file mode and the size caps are the product's.
//
// Restore is built to survive a hostile archive. An entry name is checked the
// same way on every host before anything is written: relative, clean, forward
// slashes, no "..", no backslash, colon, control byte or Windows device name,
// and no second entry that names the same file, case folded, or a directory
// another entry is a file under. Only regular files are accepted; links,
// devices and directory entries are refused, not skipped. Entry count, entry
// size and total size are capped before a byte is copied. Every write goes
// through an [os.Root], so nothing lands outside the directory it was meant
// for, and nothing live changes until [Replacement.Commit], which moves each
// original aside and puts it back if any step fails.
package supportbundle

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

var (
	// ErrArchive reports an archive refused as malformed or unsafe. Nothing
	// live has changed when it is returned.
	ErrArchive = errors.New("supportbundle: refusing archive")

	// ErrUnsafeTarget reports a restore refused because a destination is a
	// link, is not a regular file, sits under a link, or is owned by someone
	// other than the owner of the directory holding it.
	ErrUnsafeTarget = errors.New("supportbundle: refusing to restore over")
)

// maxNameBytes bounds an entry name and maxComponentBytes each element of it.
// A product's member names are short; the element cap leaves room under the
// common 255-byte limit for the side-file suffix a restore adds.
const (
	maxNameBytes      = 1024
	maxComponentBytes = 200
)

// checkName reports whether name is safe to unpack on any host: a clean,
// relative, slash-separated path of plain components. The rule does not
// depend on the host, so an archive refused on Windows is refused on Linux
// too, and the reverse.
func checkName(name string) error {
	switch {
	case name == "" || len(name) > maxNameBytes:
		return fmt.Errorf("%w: entry name %q is empty or too long", ErrArchive, name)
	case path.Clean(name) != name || path.IsAbs(name) || !filepath.IsLocal(name):
		return fmt.Errorf("%w: %q is not a clean relative path", ErrArchive, name)
	}
	for _, part := range strings.Split(name, "/") {
		if err := checkComponent(part); err != nil {
			return fmt.Errorf("%w: %q: %w", ErrArchive, name, err)
		}
	}
	return nil
}

func checkComponent(part string) error {
	switch {
	case part == "." || part == "..":
		return errors.New("climbs out of the directory")
	case len(part) > maxComponentBytes:
		return fmt.Errorf("has an element over %d bytes", maxComponentBytes)
	case SideFile(part):
		return errors.New("is a restore's side file")
	}
	for i := range len(part) {
		switch c := part[i]; {
		case c < 0x20 || c == 0x7f:
			return errors.New("holds a control byte")
		case c == '\\' || c == ':':
			// A Windows separator, drive letter or alternate data stream.
			return fmt.Errorf("holds %q", c)
		}
	}
	// Windows drops a trailing dot or space, so "a." and "a" are one file.
	if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
		return errors.New("ends in a dot or space")
	}
	device, _, _ := strings.Cut(part, ".")
	if reservedDevice(strings.ToUpper(strings.TrimRight(device, " "))) {
		return fmt.Errorf("%q is a Windows device name", part)
	}
	return nil
}

func reservedDevice(device string) bool {
	switch device {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	port, ok := strings.CutPrefix(device, "COM")
	if !ok {
		port, ok = strings.CutPrefix(device, "LPT")
	}
	// Windows also reserves the superscript digits ¹ ² ³ as port numbers.
	return ok && (len(port) == 1 && port[0] >= '0' && port[0] <= '9' || port == "¹" || port == "²" || port == "³")
}
