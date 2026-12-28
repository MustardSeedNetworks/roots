// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// An updater that could put neither package on left its update open, with the data put back.
// Somebody has installed a release by hand since. The next run ends the old update, and
// that is no failure: nothing is left to do, and nothing was lost.
func TestARefusedUpdateEndsUnderTheReleaseInstalledByHand(t *testing.T) {
	for _, tc := range []struct {
		installed string
		// ran is a new release that had been running before the undoing, and saved something.
		ran bool
	}{{"0.29.0", false}, {"0.30.0", false}, {"0.29.0", true}, {"0.30.0", true}} {
		name := tc.installed
		if tc.ran {
			name += ", after the new release ran"
		}
		t.Run(name, func(t *testing.T) {
			f := beforeUpdate(t)
			f.method.refuses = errors.New("the package does not verify")
			f.updater.Method = struct{ update.Method }{f.method} // nobody can tell what is installed
			if tc.ran {
				f.method.refuses = nil
				f.healthy = func(string) bool {
					writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved by 0.29.0")
					f.method.refuses = errors.New("the package does not verify")
					return false
				}
			}
			if _, err := f.updater.Run(t.Context()); err == nil || !f.unfinished() {
				t.Fatalf("Run = %v, unfinished = %v", err, f.unfinished())
			}
			f.installByHand(t, tc.installed, "saved since")
			f.updater.Method, f.method.refuses, f.healthy = f.method, nil, func(string) bool { return true }
			got, err := f.updater.Run(t.Context())
			if got != "" || !errors.Is(err, update.ErrSuperseded) || f.unfinished() || f.read(t, "widget.db") != "saved since" {
				t.Fatalf("Run = %q, %v, unfinished = %v, with %q", got, err, f.unfinished(), f.read(t, "widget.db"))
			}
			st := update.StatusFor(time.Now(), tc.installed, got, err)
			want := "the update to 0.29.0 did not finish; " + tc.installed + " is installed and running, and the update did not change your data"
			if tc.installed == "0.29.0" {
				want = "the update to 0.29.0 was cut short, and 0.29.0 has been installed since; the update did not change your data"
			}
			if tc.ran {
				if err.Error() == want || f.keptData("widget.db") != "saved by 0.29.0" {
					t.Errorf("Run = %v, and %q is kept", err, f.keptData("widget.db"))
				}
			} else if err.Error() != want || f.keptData("widget.db") != "" ||
				st.Outcome != update.OutcomeInstalled || st.From != "0.28.0" || st.To != tc.installed || st.Error != "" {
				t.Errorf("Run = %v, status %+v, and %q is kept", err, st, f.keptData("widget.db"))
			}
			f.updater.Source = fakeSource{latest: "v0.31.0"}
			if got, err = f.updater.Run(t.Context()); err != nil || got != "0.31.0" {
				t.Errorf("the next update: %q, %v", got, err)
			}
		})
	}
}

func TestSameDataSeesEveryDifference(t *testing.T) {
	big := strings.Repeat("x", 200<<10)
	for name, tc := range map[string]struct {
		change func(t *testing.T, dir string)
		same   bool
	}{
		"nothing":                 {func(*testing.T, string) {}, true},
		"what the updater writes": {func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "update-status.json"), "{}") }, true},
		"a file of the product":   {func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "update-plan.json"), "{}") }, false},
		"what stays":              {func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "token"), "new") }, true},
		"the settings":            {func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "update.json"), "off") }, false},
		"the same name below":     {func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "sub", "update-x"), "new") }, false},
		"one byte at the end":     {func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "sub", "big"), big[1:]+"y") }, false},
		"another size":            {func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "sub", "big"), big+"x") }, false},
		"a file less": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "sub", "big")); err != nil {
				t.Fatal(err)
			}
		}, false},
		"a folder instead": {func(t *testing.T, dir string) {
			path := filepath.Join(dir, "update.json")
			if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
				t.Fatal(err)
			}
		}, false},
		"another link": {func(t *testing.T, dir string) {
			if runtime.GOOS == "windows" {
				t.Skip("a Windows data directory holds no links")
			}
			path := filepath.Join(dir, "link")
			if err := errors.Join(os.Remove(path), os.Symlink("update.json", path)); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var dirs []string
			for range 2 {
				dir := t.TempDir()
				dirs = append(dirs, dir)
				if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(dir, "sub", "big"), big)
				writeFile(t, filepath.Join(dir, "sub", "update-x"), "x")
				writeFile(t, filepath.Join(dir, "update.json"), "on")
				writeFile(t, filepath.Join(dir, "token"), "old")
				if runtime.GOOS != "windows" {
					if err := os.Symlink("sub", filepath.Join(dir, "link")); err != nil {
						t.Fatal(err)
					}
				}
			}
			tc.change(t, dirs[1])
			if same, err := update.SameData(dirs[0], dirs[1], []string{"token"}); err != nil || same != tc.same {
				t.Errorf("same = %v, %v; want %v", same, err, tc.same)
			}
		})
	}
}
