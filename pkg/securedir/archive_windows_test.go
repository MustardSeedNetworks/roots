// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// An archive goes where the operator says, and that can be the service's own
// directory, spelled in many ways.
func TestCreateFileInTheServicesDirectory(t *testing.T) {
	dir, _ := serviceDir(t, forTheService)
	below := filepath.Join(dir, "data folder")
	if err := Ensure(below, Options{}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", link, below).CombinedOutput(); err != nil {
		t.Fatalf("make a junction: %v: %s", err, out)
	}
	for name, in := range map[string]string{
		"itself": dir, "below": below, "another case": strings.ToUpper(below),
		"long prefix": `\\?\` + below, "short name": shortName(t, below), "junction": link,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(in, "a.tar.gz")
			t.Cleanup(func() { _ = os.Remove(path) })
			write(t, path, []string{filepath.Join(dir, "missing"), dir})
			if err := Verify(dir, Options{}); err != nil {
				t.Errorf("the service refuses its directory: %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "secret" {
				t.Errorf("the elevated administrator reads %q, %v", got, err)
			}
			if err := ReplaceFile(path, []string{dir}, func(w io.Writer) error {
				_, err := io.WriteString(w, "new")
				return err
			}); err != nil {
				t.Fatalf("ReplaceFile: %v", err)
			}
			if err := Verify(dir, Options{}); err != nil {
				t.Errorf("the service refuses its directory after ReplaceFile: %v", err)
			}
		})
	}
}

// A directory beside the service's, with a name that begins like it, is not in it.
func TestCreateFileBesideTheServicesDirectory(t *testing.T) {
	parent := t.TempDir()
	service, beside := filepath.Join(parent, "Seed"), filepath.Join(parent, "Seed-backups")
	for _, dir := range []string{service, beside} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(beside, "a.tar.gz")
	write(t, path, []string{service})
	if desc, _ := readNamed(t, path); !slices.Contains(grantees(desc), "0x0:"+currentUserSID(t)) {
		t.Errorf("access granted to %v; want the operator's account too", grantees(desc))
	}
}

func TestRestoreArchivesTakesEachOnItsOwn(t *testing.T) {
	dir, state := serviceDir(t, forTheService)
	user := currentUserSID(t)
	for name, sddl := range map[string]string{
		"a-planted.tar.gz": forTheService + "(A;;FA;;;" + guestOf(t) + ")",
		"b-mine.TAR.GZ":    forTheService + "(A;;FA;;;" + user + ")",
		"c-planted.tar.gz": forTheService + "(A;;FA;;;" + guestOf(t) + ")",
		"d-mine.tar.gz":    forTheService + "(A;;FA;;;" + user + ")",
		"e-right.tar.gz":   forTheService,
		"notes.txt":        forTheService + "(A;;FA;;;" + user + ")",
	} {
		path := filepath.Join(dir, name)
		if err := WriteFile(path, []byte(name), Options{}); err != nil {
			t.Fatal(err)
		}
		setDACL(t, path, sddl)
	}
	restored, err := RestoreArchives(dir, Options{})
	if !slices.Equal(restored, []string{"b-mine.TAR.GZ", "d-mine.tar.gz"}) {
		t.Errorf("restored %v; want the two archives of this account", restored)
	}
	if !errors.Is(err, ErrUnsafeAccess) {
		t.Errorf("RestoreArchives = %v; want the planted ones refused", err)
	}
	advice := strings.Split(RepairAdvice(err), "\n")
	if len(advice) != 2 || !strings.Contains(advice[0], "a-planted") || !strings.Contains(advice[1], "c-planted") {
		t.Errorf("advice %q; want a line for each refused file", advice)
	}
	if err = Verify(dir, Options{}); err == nil {
		t.Error("Verify accepts the directory; the refused files were changed")
	}
	if got, readErr := os.ReadFile(state); readErr != nil || string(got) != "kept" {
		t.Errorf("another file holds %q, %v", got, readErr)
	}
	if restored, err = RestoreArchives(filepath.Join(dir, "missing"), Options{}); err != nil || restored != nil {
		t.Errorf("without a directory = %v, %v; want nothing to do", restored, err)
	}
}

func write(t *testing.T, path string, serviceDirs []string) {
	t.Helper()
	file, err := CreateFile(path, serviceDirs)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	if _, err = file.WriteString("secret"); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
}

// shortName is path as DOS names it, or path itself where the volume makes none.
func shortName(t *testing.T, path string) string {
	t.Helper()
	long, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_PATH)
	if _, err = windows.GetShortPathName(long, &buf[0], windows.MAX_PATH); err != nil {
		t.Fatal(err)
	}
	return windows.UTF16ToString(buf)
}
