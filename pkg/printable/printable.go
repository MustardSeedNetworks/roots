// SPDX-License-Identifier: BUSL-1.1

// Package printable keeps a printed document honest about text its fonts
// cannot draw. A PDF library puts a box, a dot or another letter in the place
// of a character the font lacks; [Fonts.Escape] writes the character's code
// there instead, and [Fonts.Missing] names the characters for a caller that
// would rather refuse the text.
package printable

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/font/sfnt"
	"golang.org/x/text/unicode/norm"
)

// Fonts are the fonts a document is set in. A character counts as printable
// only when every one of them can draw it, so a text may be set in any. Fonts
// is safe for concurrent use.
type Fonts struct {
	fonts []*sfnt.Font
}

// New reads the TrueType or OpenType fonts in files.
func New(files ...[]byte) (*Fonts, error) {
	f := &Fonts{}
	for i, data := range files {
		font, err := sfnt.Parse(data)
		if err != nil {
			return nil, fmt.Errorf("read font %d: %w", i, err)
		}
		f.fonts = append(f.fonts, font)
	}
	return f, nil
}

// Missing is the characters of text, each once, that cannot be printed: those
// a font lacks, and those that show nothing but move or hide the text around
// them, such as a line break or a change of direction. A byte that is not
// UTF-8 is reported as [utf8.RuneError].
func (f *Fonts) Missing(text string) []rune {
	var missing []rune
	for r, size := range characters(text) {
		if !f.printable(r, size) && !slices.Contains(missing, r) {
			missing = append(missing, r)
		}
	}
	return missing
}

// Escape is text with each character of [Fonts.Missing] written as its code,
// such as \u{987e}, and each byte that is not UTF-8 as \x{ff}. All of the
// result can be printed. A letter and its combining accent become the one
// character they form, where there is one.
func (f *Fonts) Escape(text string) string {
	var b strings.Builder
	rest := norm.NFC.String(text)
	for r, size := range characters(text) {
		switch {
		case f.printable(r, size):
			b.WriteRune(r)
		case notUTF8(r, size):
			fmt.Fprintf(&b, "\\x{%x}", rest[0])
		default:
			fmt.Fprintf(&b, "\\u{%x}", r)
		}
		rest = rest[size:]
	}
	return b.String()
}

// characters yields each character of text in its composed form, with the
// bytes it takes.
func characters(text string) func(yield func(rune, int) bool) {
	return func(yield func(rune, int) bool) {
		for rest := norm.NFC.String(text); rest != ""; {
			r, size := utf8.DecodeRuneInString(rest)
			if !yield(r, size) {
				return
			}
			rest = rest[size:]
		}
	}
}

func notUTF8(r rune, size int) bool { return r == utf8.RuneError && size == 1 }

func (f *Fonts) printable(r rune, size int) bool {
	if notUTF8(r, size) || !unicode.IsPrint(r) && r != '\u00a0' {
		return false
	}
	for _, font := range f.fonts {
		if index, err := font.GlyphIndex(nil, r); err != nil || index == 0 {
			return false
		}
	}
	return true
}
