// SPDX-License-Identifier: BUSL-1.1

package pdfdoc_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/pdfdoc"
	"github.com/MustardSeedNetworks/roots/pkg/pdfdoc/pdfdoctest"
)

// printed is the text of a document of one page that draw fills.
func printed(t *testing.T, draw func(*pdfdoc.Document)) []string {
	t.Helper()
	return pdfdoctest.Text(t, output(t, draw))
}

func output(t *testing.T, draw func(*pdfdoc.Document)) []byte {
	t.Helper()
	doc, err := pdfdoc.New()
	if err != nil {
		t.Fatal(err)
	}
	doc.AddPage()
	doc.SetFont("", 10)
	draw(doc)
	var file bytes.Buffer
	if err = doc.Output(&file); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

func TestCellFormatPrintsAnyText(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"Café ñ":         "Café ñ",
		"Сеть":           "Сеть",
		"家📶":             `\u{5bb6}\u{1f4f6}`,
		"two\nlines":     `two\u{a}lines`,
		"not UTF-8 \xe9": `not UTF-8 \x{e9}`,
	} {
		for _, style := range []string{"", "B", "I"} {
			got := printed(t, func(doc *pdfdoc.Document) {
				doc.SetFont(style, 10)
				doc.CellFormat(0, 5, text, "", 1, "L", false, 0, "")
			})
			if !slices.Equal(got, []string{want}) {
				t.Errorf("style %q prints %q as %q, want %q", style, text, got, want)
			}
		}
	}
}

func TestCellFormatCutsBetweenCharacters(t *testing.T) {
	t.Parallel()
	got := printed(t, func(doc *pdfdoc.Document) {
		doc.CellFormat(30, 5, strings.Repeat("家", 10), "", 1, "L", false, 0, "")
		doc.CellFormat(30, 5, "Conmutador del Edificio Núñez", "", 1, "L", false, 0, "")
	})
	code, cut := strings.CutSuffix(got[0], "…")
	if !cut || code == "" || strings.ReplaceAll(code, `\u{5bb6}`, "") != "" {
		t.Errorf("a cell of codes reads %q, want whole codes and an ellipsis", got[0])
	}
	if name, short := strings.CutSuffix(got[1], "…"); !short || !strings.HasPrefix("Conmutador del Edificio Núñez", name) {
		t.Errorf("a long name reads %q", got[1])
	}
}

func TestLinesAreWhatMultiCellPrints(t *testing.T) {
	t.Parallel()
	const text = "One\ttab and a line that is too long for its cell\r\nCafé 家📶\n\nlast"
	var lines []string
	got := printed(t, func(doc *pdfdoc.Document) {
		lines = doc.Lines(text, 40)
		doc.MultiCell(40, 5, text, "", "L", false)
	})
	// An empty line prints nothing.
	want := slices.DeleteFunc(slices.Clone(lines), func(line string) bool { return line == "" })
	if !slices.Equal(got, want) {
		t.Errorf("Lines gives %q, MultiCell prints %q", want, got)
	}
	if len(lines) != len(want)+1 || !strings.HasPrefix(lines[0], "One tab") || !slices.Contains(lines, `Café \u{5bb6}\u{1f4f6}`) {
		t.Errorf("the lines are %q", lines)
	}
}

func TestKeepTogether(t *testing.T) {
	t.Parallel()
	pages := func(at, height float64) [][]string {
		return pdfdoctest.Pages(t, output(t, func(doc *pdfdoc.Document) {
			doc.SetAutoPageBreak(true, 20)
			doc.CellFormat(0, 5, "Above", "", 1, "L", false, 0, "")
			doc.SetXY(10, at)
			doc.KeepTogether(height)
			doc.CellFormat(0, 5, "Heading", "", 1, "L", false, 0, "")
		}))
	}
	// An A4 page is 297 mm high, so with this margin its text ends at 277.
	if got := pages(247, 29.9); len(got) != 1 {
		t.Errorf("what fits is on pages %q, want one", got)
	}
	if got := pages(247, 30.1); len(got) != 2 || !slices.Equal(got[1], []string{"Heading"}) {
		t.Errorf("what does not fit is on pages %q, want the heading on the second", got)
	}
}
