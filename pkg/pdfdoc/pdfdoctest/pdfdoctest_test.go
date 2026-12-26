// SPDX-License-Identifier: BUSL-1.1

package pdfdoctest_test

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/pdfdoc/pdfdoctest"
)

// A compressed stream whose last byte is a
// CR still yields its text.
func TestTextKeepsAStreamEndingInCR(t *testing.T) {
	t.Parallel()
	var shown string
	var compressed bytes.Buffer
	for i := 0; ; i++ {
		shown = fmt.Sprintf("row %d", i)
		compressed.Reset()
		w := zlib.NewWriter(&compressed)
		// The padding makes deflate compress rather than store the text, so
		// the shown string cannot be read off the raw bytes.
		utf16 := "\x00" + strings.Join(strings.Split(shown, ""), "\x00")
		if _, err := fmt.Fprintf(w, "%sBT 31.19 79.50 Td (%s)Tj ET\n", strings.Repeat("q 0.392 g Q\n", 20), utf16); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if bytes.HasSuffix(compressed.Bytes(), []byte("\r")) {
			break
		}
	}
	pdf := fmt.Appendf(nil, "<</Filter /FlateDecode /Length %d>>\nstream\n%s\nendstream\n",
		compressed.Len(), compressed.Bytes())

	if got := pdfdoctest.Text(t, pdf); !slices.Equal(got, []string{shown}) {
		t.Errorf("read %q, want %q", got, shown)
	}
}
