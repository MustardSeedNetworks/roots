// SPDX-License-Identifier: BUSL-1.1

package runas_test

import (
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

// Nothing behind a link is read, wherever the link is, and no pipe is waited for.
func TestReadFileOnWindowsStaysOnThePath(t *testing.T) {
	dir := t.TempDir()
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
	dir := t.TempDir()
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
