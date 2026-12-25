// SPDX-License-Identifier: BUSL-1.1

// Package pdfdoc is a PDF whose cells print any text. It is set in the Go
// fonts, which have Latin, Greek and Cyrillic letters. What a report looks like
// is the product's.
package pdfdoc

import (
	"fmt"
	"io"
	"strings"

	"github.com/go-pdf/fpdf"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/MustardSeedNetworks/roots/pkg/printable"
)

// font is the name the document knows its fonts by.
const font = "Go"

// Document is a PDF of A4 pages, measured in millimetres. Its cells print any
// text: a character the fonts lack is printed as its code, because fpdf would
// draw a box for it, and panics on an emoji.
//
// The PDF itself is out of reach, so no text gets into it but through the
// methods here.
type Document struct {
	drawing

	pdf   *fpdf.Fpdf
	fonts *printable.Fonts
}

// drawing is what a report uses of [fpdf.Fpdf] that takes no text.
type drawing interface {
	AddPage()
	ClearError()
	Err() bool
	GetMargins() (left, top, right, bottom float64)
	GetPageSize() (width, height float64)
	GetX() float64
	GetY() float64
	ImageOptions(name string, x, y, w, h float64, flow bool, options fpdf.ImageOptions, link int, linkStr string)
	Line(x1, y1, x2, y2 float64)
	Ln(height float64)
	Output(w io.Writer) error
	Rect(x, y, w, h float64, style string)
	RegisterImageOptionsReader(name string, options fpdf.ImageOptions, r io.Reader) *fpdf.ImageInfoType
	SetAutoPageBreak(auto bool, margin float64)
	SetDrawColor(r, g, b int)
	SetFillColor(r, g, b int)
	SetMargins(left, top, right float64)
	SetTextColor(r, g, b int)
	SetX(x float64)
	SetXY(x, y float64)
}

// New is an empty document, before its first page.
func New() (*Document, error) {
	fonts, err := printable.New(goregular.TTF, gobold.TTF, goitalic.TTF)
	if err != nil {
		return nil, fmt.Errorf("read the fonts: %w", err)
	}
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.AddUTF8FontFromBytes(font, "", goregular.TTF)
	pdf.AddUTF8FontFromBytes(font, "B", gobold.TTF)
	pdf.AddUTF8FontFromBytes(font, "I", goitalic.TTF)
	return &Document{drawing: pdf, pdf: pdf, fonts: fonts}, nil
}

// SetFont selects the regular (""), bold ("B") or italic ("I") style and the
// size in points.
func (d *Document) SetFont(style string, size float64) { d.pdf.SetFont(font, style, size) }

// CellFormat prints text on one line, cut to the cell's width.
func (d *Document) CellFormat(
	width, height float64, text, border string, ln int, align string, fill bool, link int, linkStr string,
) {
	d.pdf.CellFormat(width, height, d.fit(text, width), border, ln, align, fill, link, linkStr)
}

// MultiCell prints text on as many lines as it needs, all starting where the
// first one does.
func (d *Document) MultiCell(width, height float64, text, border, align string, fill bool) {
	d.pdf.MultiCell(width, height, d.block(text), border, align, fill)
}

// Lines is text broken into the lines on which [Document.MultiCell] prints it
// in a cell of width.
func (d *Document) Lines(text string, width float64) []string {
	return d.pdf.SplitText(d.block(text), width)
}

// block is text as it is printed on several lines: its line breaks stay, and a
// tab is a space.
func (d *Document) block(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = d.fonts.Escape(strings.ReplaceAll(line, "\t", " "))
	}
	return strings.Join(lines, "\n")
}

// KeepTogether starts a new page unless height still fits on this one, so that
// a heading is not left alone at the foot of a page.
func (d *Document) KeepTogether(height float64) {
	_, pageHeight := d.pdf.GetPageSize()
	if _, bottom := d.pdf.GetAutoPageBreak(); d.pdf.GetY()+height > pageHeight-bottom {
		d.pdf.AddPage()
	}
}

// fit is text as it is printed in a cell of width, 0 being up to the right
// margin. What does not fit is cut between characters, never inside a code,
// and ends in an ellipsis.
func (d *Document) fit(text string, width float64) string {
	if width == 0 {
		pageWidth, _ := d.pdf.GetPageSize()
		_, _, right, _ := d.pdf.GetMargins()
		width = pageWidth - right - d.pdf.GetX()
	}
	margin := d.pdf.GetCellMargin()
	room := width - margin - margin
	printed := d.fonts.Escape(text)
	if d.pdf.GetStringWidth(printed) <= room {
		return printed
	}
	const ellipsis = "…"
	fitted := ""
	for end := range text {
		printed = d.fonts.Escape(text[:end])
		if d.pdf.GetStringWidth(printed+ellipsis) > room {
			break
		}
		fitted = printed
	}
	return fitted + ellipsis
}
