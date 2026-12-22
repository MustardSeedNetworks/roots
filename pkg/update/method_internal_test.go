// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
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

// The Windows zip install takes the binary from the zip's own member, keeps
// the old one as .old, and writes every other file the zip ships. A file the
// zip does not hold stays.
func TestZipInstallReplacesTheBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "widget.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"README.md": "old readme", "notes.txt": "operator's"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(t.TempDir(), "widget.zip")
	writeZip(t, archive, map[string]string{
		"widget.exe": "new", "configs/widget.json": "config", "README.md": "new readme",
	})

	if err := (windowsMethod{name: "widget", exe: exe}).Apply(t.Context(), archive); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	for path, want := range map[string]string{
		exe:                             "new",
		exe + ".old":                    "old",
		filepath.Join(dir, "README.md"): "new readme",
		filepath.Join(dir, "configs", "widget.json"): "config",
		filepath.Join(dir, "notes.txt"):              "operator's",
	} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", filepath.Base(path), got, err, want)
		}
	}
}

func TestCopyMemberStopsAtItsLimit(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "widget.zip")
	writeZip(t, archive, map[string]string{"widget.exe": "12345678"})
	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	var out bytes.Buffer
	if err = copyMember(&out, zr.File[0], 8); err != nil || out.String() != "12345678" {
		t.Fatalf("a file of exactly the limit: %q, %v", out.String(), err)
	}
	out.Reset()
	if err = copyMember(&out, zr.File[0], 7); err == nil || out.Len() > 8 {
		t.Fatalf("a file over the limit: wrote %d bytes, %v; want an error", out.Len(), err)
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
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != "old" {
		t.Fatalf("binary = %q, %v; want it untouched", got, err)
	}
	if _, err = os.Stat(exe + ".new"); !os.IsNotExist(err) {
		t.Fatalf("partial download left behind: %v", err)
	}
}
