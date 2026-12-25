// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"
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

// With the attempt's mark still there, a folder is not half removed.
func TestAFolderWhoseMarkStaysKeepsEverything(t *testing.T) {
	c, _, _ := testCLI(t, filepath.Join(t.TempDir(), "data"))
	dir := filepath.Join(t.TempDir(), "work")
	if err := makePrivateDir(dir, c.DataDirTrust); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, attemptName), `{"from":"1.2.0","to":"1.3.0"}`)
	put(t, filepath.Join(dir, "copy"), "results")
	// A directory that is not empty is in the way of the rename.
	if err := os.Mkdir(filepath.Join(dir, disposableName), 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, disposableName, "file"), "")
	if err := removeDisposable(dir, c.DataDirTrust); err == nil {
		t.Error("removeDisposable = nil, want why the mark stays")
	}
	for _, name := range []string{attemptName, "copy"} {
		if !exists(filepath.Join(dir, name)) {
			t.Errorf("%s is gone", name)
		}
	}
}

func TestAMarkNeedsTheInstalledVersion(t *testing.T) {
	marked := attempt{From: "1.2.0", To: "1.3.0"}
	for running, disposable := range map[string]bool{
		"1.2.0": true, "v1.2.0": true, "1.4.0": true, "1.3.0": false, "v1.3.0": false, "": false, "dev": false,
	} {
		if err := marked.startedBy(running); (err == nil) != disposable {
			t.Errorf("with %q installed: %v, want it disposable %v", running, err, disposable)
		}
	}
}
