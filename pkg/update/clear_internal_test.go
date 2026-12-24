// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"path/filepath"
	"strings"
	"testing"
)

// A run that installs nothing tidies up as well, but never while another run may
// be using the folder.
func TestCLIClearsWhatACutLeft(t *testing.T) {
	for name, tc := range map[string]struct {
		args    Args
		mode    string
		running bool
		names   int
	}{
		"no update is due":              {Args{Scheduled: true}, "off", false, 1},
		"after a boot":                  {Args{Settle: true}, "automatic", false, 1},
		"another run is under way":      {Args{Scheduled: true}, "off", true, 0},
		"another run, and after a boot": {Args{Settle: true}, "automatic", true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"`+tc.mode+`"}`)
			c, _, logged := testCLI(t, dataDir)
			u, err := lookAt(c.Product, dataDir, "", c.DataDirTrust)
			if err != nil {
				t.Fatal(err)
			}
			cut, unmarked := staging(t, u), filepath.Join(u.place, u.stagingPrefix()+"ABC")
			if err = makePrivateDir(unmarked, c.DataDirTrust); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(unmarked, "copy"), "results")
			if tc.running {
				release, err := runningIn(t, c)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}
			if err = c.Run(t.Context(), tc.args); err != nil {
				t.Errorf("Run = %v", err)
			}
			if exists(cut) != tc.running || !exists(unmarked) {
				t.Errorf("the folder of the cut is there: %v, the one without a mark: %v; want %v and true",
					exists(cut), exists(unmarked), tc.running)
			}
			if names := strings.Count(logged.String(), filepath.Base(unmarked)); names != tc.names {
				t.Errorf("the log names the folder without a mark %d times, want %d:\n%s", names, tc.names, logged)
			}
		})
	}
}
