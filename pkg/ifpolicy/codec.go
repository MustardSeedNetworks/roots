// SPDX-License-Identifier: BUSL-1.1

// Package ifpolicy is an administrator's approval of which host interfaces a
// product may use, kept in a root-owned allow-list file, and the root helper
// that edits that file for a daemon that runs unprivileged
// (msn-owner-decisions §28/§29, niac-go ADR 0011).
//
// The file holds one entry per line; blank lines and lines starting with #
// are the operator's and survive every edit. A file anyone but the operator
// account could have written is refused ([ErrUntrusted]), never half-trusted.
// Edits take a root-only lock beside the file, re-read it under that lock and
// replace it atomically, so two root writers never lose each other's edit.
//
// What one entry means is the product's: a [Codec] parses, formats and
// reconciles entries. [Names] is the codec for a product that approves bare
// interface names; NIAC supplies its own direct/access/trunk grammar.
//
// The file has no format number. A line that is no entry makes the whole file
// [ErrMalformed]: it approves nothing and no edit changes it. A later grammar that
// an older release would misread therefore begins with a line that has a control
// character in it, such as a tab between two words, which no grammar takes for an
// interface. A space is not enough, because names on Windows have spaces.
//
// Mechanism only. The file's path, the helper's socket and service account,
// the routes, audit events and every user-facing sentence stay in the product.
package ifpolicy

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// Codec is a product's entry grammar.
type Codec[E any] interface {
	// Parse reads one entry from a file line or request, already trimmed.
	Parse(text string) (E, error)
	// Format is the entry's canonical text; Parse(Format(e)) must equal e.
	Format(entry E) string
	// Interface is the host interface the entry approves.
	Interface(entry E) string
	// Validate rejects entries that contradict each other.
	Validate(entries []E) error
	// Transition decides how approving entry changes existing, which may
	// name any interface: which entries it replaces and what it leaves.
	Transition(existing []E, entry E) Approval[E]
}

// Approval is what approving one entry does to the entries its interface
// already has.
type Approval[E any] struct {
	// Result is the entry the file holds afterwards for what was approved:
	// the approved entry, or one the codec widened to carry it.
	Result E
	// Replaced are the existing entries Result removes or rewrites.
	Replaced []E
}

// maxNameBytes bounds an interface name. Windows friendly names are the
// longest real ones, at 256 characters.
const maxNameBytes = 256

// Names approves bare interface names: an entry is the name and nothing else.
type Names struct{}

// Parse accepts a name with no surrounding space, no control character and no
// leading #, which the file reads as a comment.
func (Names) Parse(text string) (string, error) {
	switch {
	case text == "" || len(text) > maxNameBytes:
		return "", fmt.Errorf("interface name %q must be 1 to %d bytes", text, maxNameBytes)
	case strings.TrimSpace(text) != text:
		return "", fmt.Errorf("interface name %q has surrounding space", text)
	case strings.ContainsFunc(text, unicode.IsControl):
		return "", fmt.Errorf("interface name %q has a control character", text)
	case strings.HasPrefix(text, "#"):
		return "", fmt.Errorf("interface name %q cannot start with #", text)
	}
	return text, nil
}

// Format is the name itself.
func (Names) Format(name string) string { return name }

// Interface is the name itself.
func (Names) Interface(name string) string { return name }

// Validate rejects a name listed twice.
func (Names) Validate(names []string) error {
	for i, name := range names {
		if slices.Contains(names[:i], name) {
			return fmt.Errorf("interface %q is listed twice", name)
		}
	}
	return nil
}

// Transition approves the name alongside every other; it replaces nothing.
func (Names) Transition(_ []string, name string) Approval[string] {
	return Approval[string]{Result: name}
}

// ErrUnreadable means an entry would not read back as itself from the file:
// it is empty, spans lines, has surrounding space, starts with # (the file
// reads that as a comment, so an approval written that way would vanish), or
// its codec does not parse its own output.
var ErrUnreadable = errors.New("entry would not read back from the policy file")

// checkEntry is the file's own rule on top of the codec's: the entry's line
// must read back as the same entry.
func checkEntry[E any](codec Codec[E], entry E) (string, error) {
	line := codec.Format(entry)
	switch {
	case line == "", strings.TrimSpace(line) != line, strings.ContainsAny(line, "\r\n"),
		strings.HasPrefix(line, "#"):
		return "", fmt.Errorf("%w: %q", ErrUnreadable, line)
	}
	back, err := codec.Parse(line)
	if err != nil || codec.Format(back) != line {
		return "", fmt.Errorf("%w: %q", ErrUnreadable, line)
	}
	return line, nil
}
