// SPDX-License-Identifier: BUSL-1.1

package runas_test

import (
	"cmp"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/runas"
)

const limit = 1 << 10

func put(t *testing.T, path, text string) string {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
		t.Fatal(err)
	}
	return path
}

func junction(t *testing.T, name, target string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
}

func TestReadFileOnWindows(t *testing.T) {
	dir := t.TempDir()
	file := put(t, filepath.Join(dir, "Data Folder", "settings.json"), "settings")
	var short [windows.MAX_PATH]uint16
	name, err := windows.UTF16PtrFromString(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = windows.GetShortPathName(name, &short[0], windows.MAX_PATH); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		file, strings.ToUpper(file), `\\?\` + file, windows.UTF16ToString(short[:]),
		filepath.Join(dir, "Data Folder") + `\.\settings.json`, strings.ReplaceAll(file, `\`, "/"),
	} {
		if got, readErr := runas.ReadFile(path, limit); readErr != nil || string(got) != "settings" {
			t.Errorf("%s: %q, %v", path, got, readErr)
		}
	}
	if _, err = runas.ReadFile(filepath.Join(dir, "none"), limit); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that is not there: %v", err)
	}
	t.Chdir(filepath.Dir(file))
	if got, readErr := runas.ReadFile("settings.json", limit); readErr != nil || string(got) != "settings" {
		t.Errorf("a relative path: %q, %v", got, readErr)
	}
}

// everybodysFolder is one where any user may exchange a link, whoever made it.
func everybodysFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	icacls(t, dir, "/grant", "*S-1-5-32-545:(OI)(CI)F")
	return dir
}

// Nothing behind a link is read below a folder that others may change, and no pipe is
// waited for.
func TestReadFileOnWindowsStaysOnThePath(t *testing.T) {
	dir := everybodysFolder(t)
	put(t, filepath.Join(dir, "elsewhere", "sub", "settings.json"), "planted")
	junction(t, filepath.Join(dir, "direct"), filepath.Join(dir, "elsewhere", "sub"))
	junction(t, filepath.Join(dir, "above"), filepath.Join(dir, "elsewhere"))
	refused := map[string]string{
		"the folder is a junction": filepath.Join(dir, "direct", "settings.json"),
		"one above it is":          filepath.Join(dir, "above", "sub", "settings.json"),
		"a junction itself":        filepath.Join(dir, "direct"),
		"a folder":                 filepath.Join(dir, "elsewhere"),
		"a device":                 `\\.\NUL`,
	}
	for name, path := range refused {
		if got, err := runas.ReadFile(path, limit); !errors.Is(err, runas.ErrNotServiceFile) || len(got) != 0 {
			t.Errorf("%s: read %q, %v; want ErrNotServiceFile", name, got, err)
		}
	}
}

func TestReadFileOnWindowsRefusesASymbolicLink(t *testing.T) {
	dir := everybodysFolder(t)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(put(t, filepath.Join(dir, "settings.json"), "planted"), link); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("the runner may make links, but: %v", err)
		}
		t.Skipf("this account may make no symbolic link: %v", err)
	}
	if got, err := runas.ReadFile(link, limit); !errors.Is(err, runas.ErrNotServiceFile) || len(got) != 0 {
		t.Errorf("read %q, %v; want ErrNotServiceFile", got, err)
	}
}

// administratorsFolder is one as the installer makes it, which no user's folder is above.
func administratorsFolder(t *testing.T) string {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		if os.Getenv("CI") != "" {
			t.Fatal("the runner is an administrator, but this process is not elevated")
		}
		t.Skip("needs an administrator to give files to another account")
	}
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(programData, "runas-test-"+rand.Text())
	if err = os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	icacls(t, dir, "/inheritance:r", "/grant", "*S-1-5-32-544:(OI)(CI)F", "*S-1-5-18:(OI)(CI)F")
	icacls(t, dir, "/setowner", "*S-1-5-32-544")
	return dir
}

func icacls(t *testing.T, path string, args ...string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "icacls", append([]string{path}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("icacls %s %v: %v: %s", path, args, err, out)
	}
}

func TestReadFileOnWindowsFollowsAnAdministratorsLink(t *testing.T) {
	const administrators, users = "*S-1-5-32-544", "*S-1-5-32-545"
	for name, tc := range map[string]struct {
		link, file string // below the test's folder
		target     string // moved if empty
		owner      string
		grant      string // what everybody may do with the link
		want       bool
	}{
		"the folder is a link":               {link: "link", file: `link\settings.json`, owner: administrators, want: true},
		"a link in the middle":               {link: "link", file: `link\sub\settings.json`, owner: administrators, want: true},
		"a link of another account":          {link: "link", file: `link\settings.json`, owner: users},
		"another account's, in the middle":   {link: "link", file: `link\sub\settings.json`, owner: users},
		"a link that everybody may change":   {link: "link", file: `link\settings.json`, owner: administrators, grant: users + ":F"},
		"in a folder that everybody changes": {link: `open\link`, file: `open\link\settings.json`, owner: administrators},
		"to a folder that everybody changes": {link: "link", file: `link\settings.json`, target: `open\moved`, owner: administrators},
	} {
		t.Run(name, func(t *testing.T) {
			dir := administratorsFolder(t)
			put(t, filepath.Join(dir, "moved", "settings.json"), "settings")
			put(t, filepath.Join(dir, "moved", "sub", "settings.json"), "settings")
			put(t, filepath.Join(dir, "open", "moved", "settings.json"), "settings")
			icacls(t, filepath.Join(dir, "open"), "/grant", users+":F")
			link := filepath.Join(dir, tc.link)
			junction(t, link, filepath.Join(dir, cmp.Or(tc.target, "moved")))
			icacls(t, link, "/setowner", tc.owner, "/L")
			if tc.grant != "" {
				icacls(t, link, "/grant", tc.grant, "/L")
			}
			got, err := runas.ReadFile(filepath.Join(dir, tc.file), limit)
			if tc.want {
				if err != nil || string(got) != "settings" {
					t.Errorf("read %q, %v; want the file behind the link", got, err)
				}
				if _, err = runas.ReadFile(filepath.Join(link, "none"), limit); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("a file that is not there: %v", err)
				}
				return
			}
			if !errors.Is(err, runas.ErrNotServiceFile) || len(got) != 0 {
				t.Errorf("read %q, %v; want ErrNotServiceFile", got, err)
			}
		})
	}
}
