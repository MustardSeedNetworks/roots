// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"testing"
)

func TestCheckUndone(t *testing.T) {
	for name, test := range map[string]struct {
		versions []string
		broken   string
		stops    bool
	}{
		"nothing installed":     {},
		"an older one is back":  {versions: []string{"1.2.2"}, stops: true},
		"a newer one is back":   {versions: []string{"1.3.0"}, stops: true},
		"another build of it":   {versions: []string{widget.Version}},
		"that and an older one": {versions: []string{widget.Version, "1.2.2"}, stops: true},
		"Windows does not say":  {broken: "versions"},
		"it says only a part":   {versions: []string{"1.2.2"}, broken: "versions", stops: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, f, _ := setupTest(t)
			f.others, f.broken = test.versions, test.broken
			if err := checkUndone(s); errors.Is(err, errUndone) != test.stops || (err != nil) != test.stops {
				t.Errorf("checkUndone = %v, want it to stop: %t", err, test.stops)
			}
			if err := checkVersions(s); (err != nil) != (test.broken != "") {
				t.Errorf("checkVersions = %v", err)
			}
		})
	}
}
