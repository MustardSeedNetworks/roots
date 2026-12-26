// SPDX-License-Identifier: BUSL-1.1

// Package reporttexttest checks a product's report texts, and a report printed
// in both languages, for tests.
package reporttexttest

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/reporttext"
)

var (
	placeholder = regexp.MustCompile(`\{\{\w+\}\}`)
	word        = regexp.MustCompile(`\p{L}{2,}`)
)

// SameTexts fails unless two files have the same texts, each takes the same
// values in both, and none is worded alike but those named in alike.
func SameTexts(t *testing.T, english, spanish []byte, alike ...string) {
	t.Helper()
	en, err := reporttext.Read(english)
	if err != nil {
		t.Fatal(err)
	}
	es, err := reporttext.Read(spanish)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := slices.Sorted(maps.Keys(en)), slices.Sorted(maps.Keys(es)); !slices.Equal(a, b) {
		t.Fatalf("the texts differ:\n%v\n%v", a, b)
	}
	for key := range en {
		a, b := placeholder.FindAllString(en[key], -1), placeholder.FindAllString(es[key], -1)
		slices.Sort(a)
		slices.Sort(b)
		if !slices.Equal(a, b) {
			t.Errorf("%s takes %v in English and %v in Spanish", key, a, b)
		}
		worded := word.MatchString(placeholder.ReplaceAllString(en[key], ""))
		if worded && en[key] == es[key] && !slices.Contains(alike, key) {
			t.Errorf("%s is %q in both languages", key, en[key])
		}
	}
}

// SharedWords is every word that two printings of one report have in common,
// in lower case and in order. A test compares them with the words it expects,
// names, units and the words both languages have, so that a text the report
// still writes in English stands out.
func SharedWords(english, spanish []string) []string {
	words := func(lines []string) map[string]bool {
		found := map[string]bool{}
		for _, line := range lines {
			for _, w := range word.FindAllString(strings.ToLower(line), -1) {
				found[w] = true
			}
		}
		return found
	}
	en, es := words(english), words(spanish)
	maps.DeleteFunc(en, func(w string, _ bool) bool { return !es[w] })
	return slices.Sorted(maps.Keys(en))
}
