// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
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
	spellings := map[string]string{"another case": strings.ToUpper(dir), "a prefix": `\\?\` + dir}
	long, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	short := make([]uint16, windows.MAX_PATH)
	if n, shortErr := windows.GetShortPathName(long, &short[0], windows.MAX_PATH); shortErr != nil || n == 0 {
		t.Logf("no short name: %v", shortErr)
	} else {
		spellings["a short name"] = windows.UTF16ToString(short)
	}
	for name, spelled := range spellings {
		for _, sub := range []string{"", "new"} {
			a, b := filepath.Join(spelled, sub), filepath.Join(dir, sub)
			if same, sameErr := SameFile(a, b); sameErr != nil || !same {
				t.Errorf("%s: SameFile(%q, %q) = %v, %v; want true", name, a, b, same, sameErr)
			}
		}
	}
}
