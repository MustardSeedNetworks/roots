// SPDX-License-Identifier: BUSL-1.1

package supportbundle_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
	"github.com/MustardSeedNetworks/roots/pkg/supportbundle"
)

var testLimits = supportbundle.Limits{Entries: 16, EntryBytes: 1 << 16, TotalBytes: 1 << 18}

// tarEntry is one hand-built header, for archives the writers here refuse to
// produce.
type tarEntry struct {
	name     string
	typeflag byte
	body     string
	link     string
	mode     int64
}

func reg(name, body string) tarEntry { return tarEntry{name: name, typeflag: tar.TypeReg, body: body} }

func buildArchive(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		mode := e.mode
		if mode == 0 {
			mode = 0o600
		}
		header := &tar.Header{
			Name: e.name, Typeflag: e.typeflag, Linkname: e.link, Mode: mode,
			Size: int64(len(e.body)), Format: tar.FormatPAX,
		}
		if e.typeflag != tar.TypeReg {
			header.Size = 0
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatalf("header %q: %v", e.name, err)
		}
		if header.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// readAll returns every member of archive by name, as Read hands them over.
func readAll(t *testing.T, archive []byte) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := supportbundle.Read(bytes.NewReader(archive), testLimits, func(e supportbundle.Entry) error {
		data, err := io.ReadAll(e.Body)
		got[e.Name] = string(data)
		return err
	})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return got
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// readTree returns every regular file under dir, hidden staging and aside
// files included, so a leftover shows up as an unexpected entry.
func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	fsys := openRoot(t, dir).FS()
	err := fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		content, readErr := fs.ReadFile(fsys, name)
		tree[name] = string(content)
		return readErr
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func newSwap(t *testing.T, dir string) *supportbundle.Replacement {
	t.Helper()
	swap, err := supportbundle.NewReplacement(dir)
	if err != nil {
		t.Fatal(err)
	}
	return swap
}

func skipWithoutSymlinks(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("creating symbolic links needs a privilege Windows test runners lack")
	}
}

// restore is the shape every product's restore takes: read the archive into a
// swap staged under root, then commit only if the whole archive was good.
func restore(archive []byte, root *os.Root, remove []string) error {
	swap, err := supportbundle.NewReplacement(root.Name())
	if err != nil {
		return err
	}
	defer swap.Abort()
	err = supportbundle.Read(bytes.NewReader(archive), testLimits, func(e supportbundle.Entry) error {
		return swap.Write(root, e.Name, e.Body, 0o600)
	})
	if err != nil {
		return err
	}
	for _, name := range remove {
		if err = swap.Remove(root, name); err != nil {
			return err
		}
	}
	return swap.Commit()
}

func backupOf(t *testing.T, dir string, names ...string) []byte {
	t.Helper()
	root := openRoot(t, dir)
	var buf bytes.Buffer
	backup := supportbundle.NewBackup(&buf)
	if err := backup.Add("manifest.json", []byte(`{"version":1}`)); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err := backup.AddFile(name, root, name); err != nil {
			t.Fatalf("AddFile %s: %v", name, err)
		}
	}
	if err := backup.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBackupRestoreRoundTrip(t *testing.T) {
	state := map[string]string{
		"auth/credential.key": "KEY",
		"certs/server.crt":    "CERT",
		"settings.json":       `{"a":1}`,
	}
	src := t.TempDir()
	writeTree(t, src, state)
	archive := backupOf(t, src, slices.Sorted(maps.Keys(state))...)

	want := maps.Clone(state)
	want["manifest.json"] = `{"version":1}`
	if got := readAll(t, archive); !maps.Equal(got, want) {
		t.Fatalf("members = %v, want %v", got, want)
	}
	if again := backupOf(t, src, slices.Sorted(maps.Keys(state))...); !bytes.Equal(archive, again) {
		t.Error("two backups of unchanged state differ")
	}

	dst := t.TempDir()
	writeTree(t, dst, map[string]string{
		"settings.json":  "old settings",
		"stale.json":     "not in the archive",
		"unmanaged.json": "left alone",
	})
	if err := restore(archive, openRoot(t, dst), []string{"stale.json", "never-existed.json"}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	want["unmanaged.json"] = "left alone"
	if got := readTree(t, dst); !maps.Equal(got, want) {
		t.Errorf("restored tree = %v, want %v", got, want)
	}
}

func TestBackupAddFileRefusesWhatIsNotARegularFile(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"real.json": "x", "sub/inner": "y"})
	root := openRoot(t, dir)
	cases := map[string]string{"directory": "sub", "missing": "absent.json"}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("real.json", filepath.Join(dir, "link.json")); err != nil {
			t.Fatal(err)
		}
		cases["symlink"] = "link.json"
	}
	for label, rel := range cases {
		t.Run(label, func(t *testing.T) {
			backup := supportbundle.NewBackup(io.Discard)
			if err := backup.AddFile("member", root, rel); err == nil {
				t.Fatalf("AddFile(%s) succeeded", rel)
			}
		})
	}
}

// Every writer refuses a name that a restore would refuse, so it never
// produces an archive it cannot read back.
func TestWritersRefuseUnsafeNames(t *testing.T) {
	for _, name := range []string{
		"", "../x", "a/../../x", "/etc/passwd", `a\b`, "C:x", "a/C:x", "file:stream",
		"a//b", "./a", "a/", "a/.", "nul", "con.txt", "lpt1", "trailing.", "trailing ",
		"ctl\x01", "nul\x00byte", strings.Repeat("a", 1025),
	} {
		t.Run(name, func(t *testing.T) {
			if err := supportbundle.NewBackup(io.Discard).Add(name, nil); !errors.Is(err, supportbundle.ErrArchive) {
				t.Errorf("Backup.Add(%q) = %v, want ErrArchive", name, err)
			}
			if err := supportbundle.NewBundle(io.Discard, nil).Add(name, ""); !errors.Is(err, supportbundle.ErrArchive) {
				t.Errorf("Bundle.Add(%q) = %v, want ErrArchive", name, err)
			}
		})
	}
}

func TestWritersRefuseCollidingNames(t *testing.T) {
	for _, pair := range [][2]string{
		{"a.json", "a.json"},
		{"Key", "key"},
		{"certs", "certs/server.crt"},
		{"certs/server.crt", "CERTS"},
	} {
		t.Run(pair[0]+"+"+pair[1], func(t *testing.T) {
			backup := supportbundle.NewBackup(io.Discard)
			if err := backup.Add(pair[0], nil); err != nil {
				t.Fatal(err)
			}
			if err := backup.Add(pair[1], nil); !errors.Is(err, supportbundle.ErrArchive) {
				t.Errorf("second Add = %v, want ErrArchive", err)
			}
		})
	}
}

func TestBundleRedactsEveryMember(t *testing.T) {
	var buf bytes.Buffer
	r := redact.New(redact.Options{Names: []string{"receiver"}})
	bundle := supportbundle.NewBundle(&buf, r)
	members := map[string]string{
		"logs/daemon.log": "login password=hunter2 then polled with community-s3cret",
		"a-first.txt":     "community-s3cret came up before the value was known",
		"settings.json":   `{"receiver_url":"https://alerts.example/hook","interface":"eth0"}`,
		"status.txt":      "Authorization: Bearer abc.def.ghi",
	}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		if err := bundle.Add(name, members[name]); err != nil {
			t.Fatal(err)
		}
	}
	bundle.Secrets("community-s3cret")
	if err := bundle.Close(); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, buf.Bytes())
	for name, text := range got {
		for _, secret := range []string{"hunter2", "community-s3cret", "alerts.example", "abc.def.ghi"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s still carries %q: %s", name, secret, text)
			}
		}
		if !strings.Contains(text, redact.Placeholder) {
			t.Errorf("%s shows no redaction: %s", name, text)
		}
	}
	if !strings.Contains(got["settings.json"], "eth0") {
		t.Errorf("redaction removed a value that is not a credential: %s", got["settings.json"])
	}
}

func TestReadRefusesHostileArchives(t *testing.T) {
	good := reg("settings.json", "from-archive")
	many := make([]tarEntry, testLimits.Entries+1)
	for i := range many {
		many[i] = reg("f"+strings.Repeat("x", i), "")
	}
	big := strings.Repeat("b", int(testLimits.EntryBytes))
	tests := []struct {
		name    string
		archive func(t *testing.T) []byte
	}{
		{"parent traversal", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{good, reg("../escape.txt", "x")}) }},
		{"traversal hidden in a path", func(t *testing.T) []byte {
			return buildArchive(t, []tarEntry{reg("certs/../../escape.txt", "x")})
		}},
		{"unclean name", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{reg("certs/./server.crt", "x")}) }},
		{"absolute path", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{reg("/etc/passwd", "x")}) }},
		{"windows separators", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{reg(`..\escape.txt`, "x")}) }},
		{"drive letter", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{reg("C:escape.txt", "x")}) }},
		{"device name", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{reg("aux.json", "x")}) }},
		{"overlong element", func(t *testing.T) []byte {
			return buildArchive(t, []tarEntry{reg(strings.Repeat("n", 201), "x")})
		}},
		{"side file", func(t *testing.T) []byte {
			return buildArchive(t, []tarEntry{reg(".settings.json.pre-restore-ABCDEFGHIJKLMNOPQRSTUVWXYZ", "x")})
		}},
		{"symlink", func(t *testing.T) []byte {
			return buildArchive(t, []tarEntry{{name: "settings.json", typeflag: tar.TypeSymlink, link: "/etc/shadow"}})
		}},
		{"hard link", func(t *testing.T) []byte {
			return buildArchive(t, []tarEntry{good, {name: "other.json", typeflag: tar.TypeLink, link: "settings.json"}})
		}},
		{"directory entry", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{{name: "certs/", typeflag: tar.TypeDir}}) }},
		{"character device", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{{name: "tty", typeflag: tar.TypeChar}}) }},
		{"fifo", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{{name: "pipe", typeflag: tar.TypeFifo}}) }},
		{"duplicate entry", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{good, good}) }},
		{"duplicate by case", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{good, reg("Settings.JSON", "x")}) }},
		{"file under a file", func(t *testing.T) []byte {
			return buildArchive(t, []tarEntry{good, reg("settings.json/inner", "x")})
		}},
		{"oversized entry", func(t *testing.T) []byte { return buildArchive(t, []tarEntry{reg("big", big+"!")}) }},
		{"over the total", func(t *testing.T) []byte {
			entries := make([]tarEntry, 5)
			for i := range entries {
				entries[i] = reg(string(rune('a'+i)), big)
			}
			return buildArchive(t, entries)
		}},
		{"too many entries", func(t *testing.T) []byte { return buildArchive(t, many) }},
		{"not gzip", func(*testing.T) []byte { return []byte("plain text, not an archive") }},
		{"truncated mid-entry", func(t *testing.T) []byte {
			full := buildArchive(t, []tarEntry{good, reg("big", strings.Repeat("noise-", 9000))})
			return full[:len(full)/2]
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dst := t.TempDir()
			before := map[string]string{"settings.json": "precious", "other.json": "precious too"}
			writeTree(t, dst, before)

			err := restore(tc.archive(t), openRoot(t, dst), nil)
			if !errors.Is(err, supportbundle.ErrArchive) {
				t.Fatalf("restore error = %v, want ErrArchive", err)
			}
			if got := readTree(t, dst); !maps.Equal(got, before) {
				t.Errorf("a refused archive changed the directory: %v", got)
			}
			if _, statErr := os.Lstat(filepath.Join(filepath.Dir(dst), "escape.txt")); statErr == nil {
				t.Error("an entry was written outside the directory")
			}
		})
	}
}

func TestReadNeedsPositiveLimits(t *testing.T) {
	archive := buildArchive(t, []tarEntry{reg("a", "x")})
	for _, lim := range []supportbundle.Limits{
		{},
		{Entries: 1, EntryBytes: 1},
		{Entries: 1, TotalBytes: 1},
		{EntryBytes: 1, TotalBytes: 1},
		{Entries: -1, EntryBytes: 1, TotalBytes: 1},
	} {
		called := false
		err := supportbundle.Read(bytes.NewReader(archive), lim, func(supportbundle.Entry) error {
			called = true
			return nil
		})
		if err == nil || called {
			t.Errorf("Read with %+v = %v (called %v), want a refusal before reading", lim, err, called)
		}
	}
}

// A refusal the product returns stops the read with the product's error.
func TestReadStopsOnTheProductsRefusal(t *testing.T) {
	archive := buildArchive(t, []tarEntry{reg("known", "x"), reg("unknown", "y"), reg("later", "z")})
	var seen []string
	err := supportbundle.Read(bytes.NewReader(archive), testLimits, func(e supportbundle.Entry) error {
		seen = append(seen, e.Name)
		if e.Name == "unknown" {
			return supportbundle.ErrArchive
		}
		return nil
	})
	if !errors.Is(err, supportbundle.ErrArchive) || !slices.Equal(seen, []string{"known", "unknown"}) {
		t.Errorf("Read = %v after %v, want ErrArchive after known, unknown", err, seen)
	}
}

// The archive's recorded mode never reaches the disk: the product names it.
func TestRestoreIgnoresTheArchivedMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits to check")
	}
	archive := buildArchive(t, []tarEntry{{name: "tool", typeflag: tar.TypeReg, body: "#!/bin/sh", mode: 0o4777}})
	dst := t.TempDir()
	if err := restore(archive, openRoot(t, dst), nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dst, "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != 0o600 {
		t.Errorf("restored mode = %v, want -rw-------", info.Mode())
	}
}
