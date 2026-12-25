// SPDX-License-Identifier: BUSL-1.1

package printable_test

import (
	"slices"
	"testing"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/MustardSeedNetworks/roots/pkg/printable"
)

func goFonts(t *testing.T) *printable.Fonts {
	t.Helper()
	fonts, err := printable.New(goregular.TTF, gobold.TTF, goitalic.TTF)
	if err != nil {
		t.Fatal(err)
	}
	return fonts
}

func TestEscapeWritesWhatTheFontsLackAsItsCode(t *testing.T) {
	t.Parallel()
	fonts := goFonts(t)
	for _, c := range []struct {
		name, text, want string
		missing          []rune
	}{
		{"plain", "Edificio 7 ~", "Edificio 7 ~", nil},
		{"Spanish", "Edificio Núñez, Café ñ", "Edificio Núñez, Café ñ", nil},
		{"Greek and Cyrillic", "Ελλάδα Сеть", "Ελλάδα Сеть", nil},
		{"no-break space", "a\u00a0b", "a\u00a0b", nil},
		{"an accent of its own is composed", "Cafe\u0301", "Café", nil},
		{"an accent nothing is composed with", "q\u0301", `q\u{301}`, []rune{0x301}},
		{"Chinese and an emoji", "家📶家", `\u{5bb6}\u{1f4f6}\u{5bb6}`, []rune{'家', '📶'}},
		{"Hebrew", "של", `\u{5e9}\u{5dc}`, []rune{'ש', 'ל'}},
		{"line break and change of direction", "a\nb\u202e", `a\u{a}b\u{202e}`, []rune{'\n', 0x202e}},
		{"bytes that are not UTF-8", "Caf\xe9\xff!", `Caf\x{e9}\x{ff}!`, []rune{0xfffd}},
		{"the replacement character itself", "\ufffd", "\ufffd", nil},
		{"empty", "", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := fonts.Escape(c.text)
			if got != c.want {
				t.Errorf("Escape(%q) = %q, want %q", c.text, got, c.want)
			}
			if again := fonts.Escape(got); again != got {
				t.Errorf("Escape(%q) = %q, want it unchanged", got, again)
			}
			if missing := fonts.Missing(c.text); !slices.Equal(missing, c.missing) {
				t.Errorf("Missing(%q) = %q, want %q", c.text, missing, c.missing)
			}
		})
	}
}

func TestNewRefusesWhatIsNotAFont(t *testing.T) {
	t.Parallel()
	if _, err := printable.New(goregular.TTF, []byte("not a font")); err == nil {
		t.Error("New took a file that is not a font")
	}
}
