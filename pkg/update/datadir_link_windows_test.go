// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func command(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), args[0], args[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %v: %s", args, err, out)
	}
}

// linkedFolder makes a folder and a junction to it that an administrator could have
// made, outside any user's own folders.
func linkedFolder(t *testing.T) (link, folder string) {
	t.Helper()
	if !update.Privileged() {
		t.Skip("needs an administrator, whose links alone are followed")
	}
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(programData, "roots-test-"+rand.Text())
	if err = os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	command(t, "icacls", base, "/inheritance:r", "/grant", "*S-1-5-32-544:(OI)(CI)F", "*S-1-5-18:(OI)(CI)F")
	command(t, "icacls", base, "/setowner", "*S-1-5-32-544")
	folder, link = filepath.Join(base, "target", "widget"), filepath.Join(base, "link", "data")
	for _, dir := range []string{filepath.Dir(folder), folder, filepath.Dir(link)} {
		if err = os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		command(t, "icacls", dir, "/setowner", "*S-1-5-32-544")
	}
	makeLink(t, link, folder)
	return link, folder
}

func makeLink(t *testing.T, link, folder string) {
	t.Helper()
	command(t, "cmd", "/c", "mklink", "/J", link, folder)
	command(t, "icacls", link, "/setowner", "*S-1-5-32-544", "/L")
}

// spoilLink lets another account change where link leads.
var spoilLink = map[string]func(t *testing.T, link, folder string){
	"another account's link": func(t *testing.T, link, _ string) {
		t.Helper()
		command(t, "icacls", link, "/setowner", "*S-1-5-32-545", "/L")
	},
	"others can change the link": func(t *testing.T, link, _ string) {
		t.Helper()
		letAnyoneWrite(t, filepath.Dir(link))
	},
	"others can change the target": func(t *testing.T, _, folder string) {
		t.Helper()
		letAnyoneWrite(t, filepath.Dir(folder))
	},
}
