// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"archive/zip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path) // #nosec G304 -- test fixture
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, createErr := zw.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, err = w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
}

// The Windows install replaces only the binary, takes it from the zip's own
// member, and keeps the old one as .old.
func TestZipInstallReplacesTheBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "widget.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "widget.zip")
	writeZip(t, archive, map[string]string{"widget.exe": "new", "configs/widget.json": "config"})

	if err := (windowsMethod{name: "widget", exe: exe}).Apply(t.Context(), archive); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	for path, want := range map[string]string{exe: "new", exe + ".old": "old"} {
		got, err := os.ReadFile(path) // #nosec G304 -- test fixture
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", filepath.Base(path), got, err, want)
		}
	}
	// Windows has no execute bit; elsewhere the binary must stay runnable.
	info, err := os.Stat(exe)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0) {
		t.Fatalf("installed binary mode = %v, %v; want executable", info.Mode(), err)
	}
}

func TestZipWithoutTheBinaryLeavesTheInstallAlone(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "widget.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "widget.zip")
	writeZip(t, archive, map[string]string{"configs/widget.json": "config"})

	if err := (windowsMethod{name: "widget", exe: exe}).Apply(t.Context(), archive); err == nil {
		t.Fatal("Apply succeeded without a binary in the archive")
	}
	got, err := os.ReadFile(exe) // #nosec G304 -- test fixture
	if err != nil || string(got) != "old" {
		t.Fatalf("binary = %q, %v; want it untouched", got, err)
	}
	if _, err = os.Stat(exe + ".new"); !os.IsNotExist(err) {
		t.Fatalf("partial download left behind: %v", err)
	}
}
