// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckUndone(t *testing.T) {
	const older, other = "{0A6B7C1E-52D9-4F3B-9E84-1D7C3A9F2B60}", "{78CBF460-E3A5-4B4B-A7AC-0FD83950E3C5}"
	for name, test := range map[string]struct {
		installed []entry
		found     string
		broken    string
		want      error
	}{
		"nothing installed":     {},
		"an upgrade":            {installed: []entry{{older, "1.2.2"}}, found: older},
		"an upgrade of two":     {installed: []entry{{older, "1.2.2"}, {other, "1.2.1"}}, found: other + ";" + strings.ToLower(older)},
		"an older one is back":  {installed: []entry{{older, "1.2.2"}}, want: errUndone},
		"a newer one is back":   {installed: []entry{{older, "1.3.0"}}, want: errUndone},
		"back for the found":    {installed: []entry{{older, "1.2.2"}}, found: other, want: errUndone},
		"another build of it":   {installed: []entry{{older, widget.Version}}},
		"that and an older one": {installed: []entry{{other, widget.Version}, {older, "1.2.2"}}, want: errUndone},
		"Windows does not say":  {broken: "versions"},
		"it says only a part":   {installed: []entry{{older, "1.2.2"}}, broken: "versions", want: errUndone},
	} {
		t.Run(name, func(t *testing.T) {
			s, f, _ := setupTest(t)
			f.others, f.broken = test.installed, test.broken
			if err := checkUndone(s.Product, s.system, test.found); !errors.Is(err, test.want) {
				t.Errorf("checkUndone = %v, want %v", err, test.want)
			}
			if err := checkVersions(s.Product, s.system, test.found); (err != nil) != (test.broken != "") {
				t.Errorf("checkVersions = %v", err)
			}
		})
	}
	for _, found := range []string{"1.2.2", older + " Place", older + other, `C:\Windows`} {
		s, f, _ := setupTest(t)
		f.others = []entry{{older, "1.2.2"}}
		if err := checkUndone(s.Product, s.system, found); err != nil {
			t.Errorf("checkUndone(%q) = %v, want it to go on", found, err)
		}
		if err := checkVersions(s.Product, s.system, found); err == nil {
			t.Errorf("checkVersions(%q) says nothing", found)
		}
	}
}
