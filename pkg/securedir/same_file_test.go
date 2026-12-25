// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSameFile(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	data, other, link := filepath.Join(base, "data"), filepath.Join(base, "other"), filepath.Join(base, "link")
	for _, dir := range []string{data, other} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	linkDirectory(t, link, data)
	for name, tc := range map[string]struct {
		a, b string
		want bool
	}{
		"itself":                               {data, data, true},
		"an unclean name":                      {data + "/../data/", data, true},
		"a link to the directory":              {link, data, true},
		"a file through a link":                {filepath.Join(link, "file"), filepath.Join(data, "file"), true},
		"another directory":                    {other, data, false},
		"a file of the same name":              {filepath.Join(other, "file"), filepath.Join(data, "file"), false},
		"not there yet":                        {filepath.Join(data, "new"), filepath.Join(data, "new"), true},
		"not there yet, through a link":        {filepath.Join(link, "new"), filepath.Join(data, "new"), true},
		"two levels not there, through a link": {filepath.Join(link, "new", "sub"), filepath.Join(data, "new", "sub"), true},
		"not there yet, another name":          {filepath.Join(data, "new"), filepath.Join(data, "newer"), false},
		"not there yet, elsewhere":             {filepath.Join(other, "new"), filepath.Join(data, "new"), false},
		"only one is there":                    {filepath.Join(data, "new"), filepath.Join(data, "file"), false},
		"not there yet, in another case":       {filepath.Join(data, "NEW"), filepath.Join(data, "new"), runtime.GOOS == "windows"},
	} {
		for _, pair := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
			if got, err := SameFile(pair[0], pair[1]); err != nil || got != tc.want {
				t.Errorf("%s: SameFile(%q, %q) = %v, %v; want %v", name, pair[0], pair[1], got, err, tc.want)
			}
		}
	}
}

func TestSameFileCannotTellWhereALinkLeads(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "gone"), link); err != nil {
		t.Skipf("no links here: %v", err)
	}
	if same, err := SameFile(link, filepath.Join(base, "gone")); err == nil {
		t.Errorf("SameFile = %v, want an error", same)
	}
	if !MayBeSameFile(link, base) {
		t.Error("MayBeSameFile = false for what nobody can tell")
	}
}

func TestMayBeSameFileKnowsWhatSameFileKnows(t *testing.T) {
	t.Parallel()
	dir, other := t.TempDir(), t.TempDir()
	if !MayBeSameFile(dir, dir) || MayBeSameFile(dir, other) {
		t.Error("want true for one directory, false for two")
	}
}
