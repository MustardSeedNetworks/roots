// SPDX-License-Identifier: BUSL-1.1

// Package pdfdoctest reads back what a [pdfdoc.Document] prints, for tests.
package pdfdoctest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
)

var (
	stream   = regexp.MustCompile(`/Length (\d+)>>\r?\nstream\r?\n`)
	shown    = regexp.MustCompile(`(?s)Td \(((?:[^()\\]|\\.)*)\)\s*Tj`)
	unescape = strings.NewReplacer(`\\`, `\`, `\(`, "(", `\)`, ")", `\r`, "\r")
)

// Text is every string pdf prints, in drawing order.
func Text(t *testing.T, pdf []byte) []string {
	t.Helper()
	return slices.Concat(Pages(t, pdf)...)
}

// Pages is the strings each page of pdf prints, in drawing order, without the
// pages that print none. It reads what fpdf writes
// for an embedded font: UTF-16 text in compressed streams. Each stream is taken
// by its /Length, not up to the next "endstream": compressed bytes can end in a
// CR, and trimming it as a line ending drops that page's text.
func Pages(t *testing.T, pdf []byte) [][]string {
	t.Helper()
	var pages [][]string
	for _, at := range stream.FindAllSubmatchIndex(pdf, -1) {
		length, err := strconv.Atoi(string(pdf[at[2]:at[3]]))
		if err != nil || at[1]+length > len(pdf) {
			t.Fatalf("a stream runs past the end of the file: %v", err)
		}
		r, err := zlib.NewReader(bytes.NewReader(pdf[at[1] : at[1]+length]))
		if err != nil {
			continue // a letter map, stored as it is
		}
		content, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("read a page: %v", err)
		}
		var text []string
		for _, m := range shown.FindAllSubmatch(content, -1) {
			raw := []byte(unescape.Replace(string(m[1])))
			units := make([]uint16, len(raw)/binary.Size(uint16(0)))
			if _, err = binary.Decode(raw, binary.BigEndian, units); err != nil {
				t.Fatalf("read a text: %v", err)
			}
			text = append(text, string(utf16.Decode(units)))
		}
		if len(text) > 0 {
			pages = append(pages, text)
		}
	}
	if len(pages) == 0 {
		t.Fatal("the file prints no text")
	}
	return pages
}
