// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// recorded is a system's method whose package manager says whether version is whole.
type recorded struct {
	plainInstall

	whole error
}

func (m recorded) Verify(_, dir, asset string) error {
	_, err := os.Lstat(filepath.Join(dir, asset))
	return err
}

func (m recorded) Whole(context.Context, string) error { return m.whole }

// follower is second, and does its part for a step that was left out too.
type follower struct {
	second

	behind error
	asked  *[]string
}

func (f follower) WithoutPackage(_ context.Context, path, version string) error {
	*f.asked = append(*f.asked, filepath.Base(path)+" "+version)
	return f.behind
}

// A second package of the product goes on after the program's. If only the package manager is
// asked about that one, the second is still seen to, or the outcome says that nobody did.
func TestAProductsOwnPartIsDoneWhenThePackageIsLeftOut(t *testing.T) {
	refused, half := errors.New("no signature"), errors.New("half installed")
	behind := errors.New("widget-content is still 1.2.0")
	for name, tc := range map[string]struct {
		// kept is the package of the program, and refuses what is said about it.
		kept           bool
		refuses, whole error
		// silent is a method that has no OwnPart, and plain is none around the system's.
		silent, plain bool
		behind        error
		asked         []string
		detail        string
		open          bool
	}{
		"the package is gone":                {asked: []string{". 1.3.0"}},
		"the package is gone, and one lags":  {behind: behind, asked: []string{". 1.3.0"}, detail: behind.Error()},
		"the package is refused":             {kept: true, refuses: refused, asked: []string{"widget-1.3.0 1.3.0"}},
		"it is refused, and one lags":        {kept: true, refuses: refused, behind: behind, asked: []string{"widget-1.3.0 1.3.0"}, detail: behind.Error()},
		"the package goes on":                {kept: true, behind: behind},
		"the program is not whole":           {whole: half, behind: behind, open: true},
		"the product's method says nothing":  {silent: true, detail: "nobody has looked whether what else belongs to 1.3.0 is installed"},
		"there is nothing around the method": {plain: true},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"off"}`)
			c, _, _ := testCLI(t, dataDir)
			work := cutOff(t, &c, dataDir, "1.3.0", tc.refuses)
			if tc.kept {
				dir := filepath.Join(work, "1.3.0")
				if err := errors.Join(os.Mkdir(dir, 0o700), os.WriteFile(filepath.Join(dir, "widget-1.3.0"), nil, 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			build := c.updater
			c.updater = func(ctx context.Context, source string) (*Updater, error) {
				u, err := build(ctx, source)
				method := recorded{plainInstall{fail: tc.refuses}, tc.whole}
				u.Method, u.Verifier = method, method
				return u, err
			}
			var asked, installed []string
			c.Extend = func(_ context.Context, u *Updater) func() error {
				around := second{Method: u.Method, installed: &installed}
				switch {
				case tc.silent:
					u.Method = around
				case !tc.plain:
					u.Method = follower{around, tc.behind, &asked}
				}
				return func() error { return nil }
			}
			err := c.Run(t.Context(), Args{Settle: true})
			if (err != nil) != tc.open || c.unfinished() != tc.open {
				t.Fatalf("Run = %v, unfinished = %v; what the product adds never decides that", err, c.unfinished())
			}
			if !slices.Equal(asked, tc.asked) || (len(installed) > 0) != (tc.kept && tc.refuses == nil) {
				t.Errorf("asked for %q, want %q; installed %q", asked, tc.asked, installed)
			}
			status, _, err := LoadStatus(dataDir)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.open && (!strings.Contains(status.Error, tc.detail) || tc.silent != strings.Contains(status.Error, "nobody has looked") || status.Outcome != OutcomeInstalled) || strings.Contains(status.Error, behind.Error()) != (tc.detail == behind.Error()) {
				t.Errorf("status %+v, want the detail %q", status, tc.detail)
			}
			if said := strings.Contains(codesOf(status.Texts), textPartUnchecked); !tc.open && said != tc.silent {
				t.Errorf("status %+v, whose codes say that nobody has looked: %v", status, said)
			}
		})
	}
}
