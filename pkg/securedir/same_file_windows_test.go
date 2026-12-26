// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/windowstest"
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

// An administrator who may not look at the service's directory learns nothing from
// that, and must not write there as if it were another.
func TestAnAdministratorWhoMayNotLookCannotTell(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an administrator")
	}
	windowstest.DropBackupPrivileges(t)
	service := filepath.Join(sharedDir(t), "service")
	if err := os.Mkdir(service, 0o700); err != nil {
		t.Fatal(err)
	}
	setDACL(t, service, "D:P(A;OICI;FA;;;SY)")
	t.Cleanup(func() { setDACL(t, service, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)") })
	if same, err := SameFile(service, service); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("SameFile = %v, %v; want no permission", same, err)
	}
	if !MayBeSameFile(service, service) {
		t.Error("MayBeSameFile = false for the service's own directory")
	}
}
