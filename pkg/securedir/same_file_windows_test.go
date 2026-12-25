// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func linkDirectory(t *testing.T, link, target string) {
	t.Helper()
	makeJunction(t, link, target)
}

func TestSameFileKnowsEverySpelling(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "A Directory With A Long Name")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, spell := range map[string]func(*testing.T, string) string{
		"another case": func(_ *testing.T, dir string) string { return strings.ToUpper(dir) },
		"a prefix":     func(_ *testing.T, dir string) string { return `\\?\` + dir },
		"a short name": func(t *testing.T, dir string) string {
			short := shortName(t, dir)
			if filepath.Base(short) == filepath.Base(dir) {
				t.Skipf("this volume gives out no short names: %s", short)
			}
			return short
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			spelled := spell(t, dir)
			for _, sub := range []string{"", "new"} {
				a, b := filepath.Join(spelled, sub), filepath.Join(dir, sub)
				if same, err := SameFile(a, b); err != nil || !same {
					t.Errorf("SameFile(%q, %q) = %v, %v; want true", a, b, same, err)
				}
			}
		})
	}
}
