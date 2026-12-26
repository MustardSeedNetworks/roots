// SPDX-License-Identifier: BUSL-1.1

//go:build linux

package truststore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// candidateAnchorDirs is the list detectLinuxStore walks, in its order.
// Duplicated here deliberately: a test that read the production slice would
// pass whatever order the production code happens to have.
func candidateAnchorDirs() []string {
	return []string{
		"/usr/local/share/ca-certificates",
		"/etc/pki/ca-trust/source/anchors",
		"/etc/ca-certificates/trust-source/anchors",
		"/usr/share/pki/trust/anchors",
	}
}

const testPEM = "-----BEGIN CERTIFICATE-----\nZmFrZQ==\n-----END CERTIFICATE-----\n"

func TestPathExists(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if !pathExists(dir) {
		t.Errorf("pathExists(%q) = false for an existing directory", dir)
	}
	file := filepath.Join(dir, "anchor.crt")
	if writeErr := os.WriteFile(file, []byte("x"), 0o600); writeErr != nil {
		t.Fatalf("write fixture: %v", writeErr)
	}
	if !pathExists(file) {
		t.Errorf("pathExists(%q) = false for an existing file", file)
	}
	if pathExists(filepath.Join(dir, "absent")) {
		t.Error("pathExists returned true for a path that does not exist")
	}
}

// The anchor name is "<product>-root<suffix>", byte-identical to what seed,
// stem and niac wrote before this package existed: changing it would orphan
// every anchor already installed.
func TestLinuxStore_AnchorPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		store   linuxStore
		product string
		want    string
	}{
		{"debian seed", linuxStore{AnchorDir: "/usr/local/share/ca-certificates", Suffix: ".crt"}, "seed", "/usr/local/share/ca-certificates/seed-root.crt"},
		{"rhel stem", linuxStore{AnchorDir: "/etc/pki/ca-trust/source/anchors", Suffix: ".pem"}, "stem", "/etc/pki/ca-trust/source/anchors/stem-root.pem"},
		{"arch niac", linuxStore{AnchorDir: "/etc/ca-certificates/trust-source/anchors", Suffix: ".crt"}, "niac", "/etc/ca-certificates/trust-source/anchors/niac-root.crt"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.store.anchorPath(tc.product); got != tc.want {
				t.Errorf("anchorPath(%q) = %q, want %q", tc.product, got, tc.want)
			}
		})
	}
}

// TestWriteAnchorFile proves writeAnchorFile writes name inside root at
// trustAnchorMode and cannot escape root, whether by a ".." name or through a
// symlink already sitting in the anchor directory: [os.Root] rejects the
// escape instead of the write silently landing outside.
func TestWriteAnchorFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		file    string
		symlink bool
		wantErr bool
	}{
		{name: "normal name", file: "seed-root.crt"},
		{name: "parent escape", file: filepath.Join("..", "escaped.crt"), wantErr: true},
		{name: "symlink escape", file: "link.crt", symlink: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			root := filepath.Join(base, "anchors")
			if err := os.Mkdir(root, 0o750); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(base, "outside.crt")
			if err := os.WriteFile(outside, []byte("unchanged"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tt.symlink {
				if err := os.Symlink(outside, filepath.Join(root, tt.file)); err != nil {
					t.Fatal(err)
				}
			}

			dst, err := writeAnchorFile(root, tt.file, []byte(testPEM))
			if tt.wantErr {
				if err == nil {
					t.Fatal("writeAnchorFile() = nil error, want one")
				}
				if data, _ := os.ReadFile(outside); string(data) != "unchanged" {
					t.Errorf("escape attempt rewrote the outside file: %q", data)
				}
				if pathExists(filepath.Join(base, "escaped.crt")) {
					t.Error("escape attempt created a file outside root")
				}
				return
			}
			if err != nil {
				t.Fatalf("writeAnchorFile() = %v, want nil", err)
			}
			info, statErr := os.Stat(dst)
			if statErr != nil {
				t.Fatalf("stat written file: %v", statErr)
			}
			// The bundle refresh tools read the anchor as an ordinary file;
			// 0600 would leave it unreadable on distributions that drop privileges.
			if perm := info.Mode().Perm(); perm != trustAnchorMode {
				t.Errorf("anchor mode = %#o, want %#o", perm, trustAnchorMode)
			}
			if data, _ := os.ReadFile(dst); string(data) != testPEM {
				t.Errorf("content = %q, want %q", data, testPEM)
			}
		})
	}
}

// fakeStore returns a store rooted in a temp dir whose Refresh records its
// call instead of touching the host's trust bundle.
func fakeStore(t *testing.T, refreshErr error) (linuxStore, *int) {
	t.Helper()
	calls := new(int)
	return linuxStore{
		AnchorDir:    t.TempDir(),
		Suffix:       ".crt",
		Label:        "Test CA bundle",
		RefreshLabel: "fake-refresh",
		Refresh: func(context.Context) ([]byte, error) {
			*calls++
			return []byte("refresh output"), refreshErr
		},
	}, calls
}

func writeCert(t *testing.T) certData {
	t.Helper()
	return newCertData(t)
}

func TestInstallToStore(t *testing.T) {
	t.Parallel()
	t.Run("copies the anchor and refreshes", func(t *testing.T) {
		t.Parallel()
		store, calls := fakeStore(t, nil)
		cd := writeCert(t)
		res, err := installToStore(t.Context(), store, "seed", cd)
		if err != nil {
			t.Fatalf("installToStore: %v", err)
		}
		want := filepath.Join(store.AnchorDir, "seed-root.crt")
		if data, _ := os.ReadFile(want); !bytes.Equal(data, cd.pem) {
			t.Errorf("anchor %s = %q, want the canonical PEM that was fingerprinted", want, data)
		}
		if *calls != 1 {
			t.Errorf("Refresh ran %d times, want 1", *calls)
		}
		if len(res.Stores) != 1 || !strings.Contains(res.Stores[0], want) {
			t.Errorf("Stores = %q, want one naming %s", res.Stores, want)
		}
	})
	t.Run("two products keep separate anchors", func(t *testing.T) {
		t.Parallel()
		store, _ := fakeStore(t, nil)
		cert := writeCert(t)
		for _, product := range []string{"seed", "stem"} {
			if _, err := installToStore(t.Context(), store, product, cert); err != nil {
				t.Fatalf("install %s: %v", product, err)
			}
		}
		for _, product := range []string{"seed", "stem"} {
			if !pathExists(filepath.Join(store.AnchorDir, product+"-root.crt")) {
				t.Errorf("%s anchor missing", product)
			}
		}
	})
	t.Run("refresh failure carries the tool output", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("exit status 1")
		store, _ := fakeStore(t, boom)
		_, err := installToStore(t.Context(), store, "seed", writeCert(t))
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "refresh output") {
			t.Errorf("error = %v, want the refresh error and its output", err)
		}
	})
}

func TestUninstallFromStore(t *testing.T) {
	t.Parallel()
	t.Run("removes every copy of the certificate and no other", func(t *testing.T) {
		t.Parallel()
		store, calls := fakeStore(t, nil)
		cert := writeCert(t)
		for name, anchor := range map[string]certData{"seed": cert, "by-hand": cert, "stem": writeCert(t)} {
			if _, err := installToStore(t.Context(), store, name, anchor); err != nil {
				t.Fatal(err)
			}
		}
		res, err := uninstallFromStore(t.Context(), store, "seed", cert)
		if err != nil {
			t.Fatalf("uninstallFromStore: %v", err)
		}
		for _, name := range []string{"seed-root.crt", "by-hand-root.crt"} {
			if pathExists(filepath.Join(store.AnchorDir, name)) {
				t.Errorf("%s is still present", name)
			}
		}
		if !pathExists(filepath.Join(store.AnchorDir, "stem-root.crt")) {
			t.Error("stem anchor was removed")
		}
		if len(res.Stores) != 2 || len(res.Skipped) != 0 || *calls != 4 {
			t.Errorf("res = %+v, refresh calls = %d", res, *calls)
		}
	})
	t.Run("absent anchor is skipped, not an error", func(t *testing.T) {
		t.Parallel()
		store, _ := fakeStore(t, nil)
		res, err := uninstallFromStore(t.Context(), store, "seed", writeCert(t))
		if err != nil {
			t.Fatalf("uninstallFromStore: %v", err)
		}
		if len(res.Stores) != 0 || len(res.Skipped) != 1 {
			t.Errorf("res = %+v, want one skipped entry", res)
		}
	})
}

func TestUninstallFromStore_LeavesADifferentCertificate(t *testing.T) {
	t.Parallel()
	store, _ := fakeStore(t, nil)
	installed, other := writeCert(t), writeCert(t)
	if _, err := installToStore(t.Context(), store, "seed", installed); err != nil {
		t.Fatal(err)
	}
	res, err := uninstallFromStore(t.Context(), store, "seed", other)
	if err != nil {
		t.Fatalf("uninstallFromStore: %v", err)
	}
	if !pathExists(filepath.Join(store.AnchorDir, "seed-root.crt")) {
		t.Error("an anchor holding a different certificate was removed")
	}
	if len(res.Stores) != 0 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0], "different certificate") {
		t.Errorf("res = %+v, want one skipped entry naming the mismatch", res)
	}
}

// detectLinuxStore reads real system paths, so this asserts the contract it
// must satisfy on whatever distribution the test runs on rather than naming
// one distribution.
func TestDetectLinuxStore_MatchesFirstPresentAnchorDir(t *testing.T) {
	t.Parallel()
	var wantDir string
	for _, d := range candidateAnchorDirs() {
		if pathExists(d) {
			wantDir = d
			break
		}
	}

	store, ok := detectLinuxStore()
	if wantDir == "" {
		if ok {
			t.Fatalf("detectLinuxStore reported %q with no candidate anchor directory present", store.AnchorDir)
		}
		t.Skip("no supported system CA directory on this host")
	}
	if !ok {
		t.Fatalf("detectLinuxStore found nothing although %q exists", wantDir)
	}
	if store.AnchorDir != wantDir {
		t.Errorf("detectLinuxStore chose %q, want the first present candidate %q", store.AnchorDir, wantDir)
	}
	if store.Label == "" || store.RefreshLabel == "" || store.Refresh == nil {
		t.Errorf("store for %q is incomplete: %+v", wantDir, store)
	}
	if store.Suffix != ".crt" && store.Suffix != ".pem" {
		t.Errorf("unexpected anchor suffix %q", store.Suffix)
	}
}

// Every anchor the distribution reads is listed under the product's name, not
// only the file install-ca writes.
func TestTrustedInStore(t *testing.T) {
	t.Parallel()
	own := newCertData(t)
	const productCN = "The Seed Self-Signed"
	tests := map[string]struct {
		file       string
		suffixOnly bool
		commonName string
		want       int
	}{
		"no anchor":                  {"", true, productCN, 0},
		"the product's":              {"seed-root.crt", true, productCN, 1},
		"a different name":           {"seed-root.crt", true, "stemd", 0},
		"one added by hand":          {"other-host.crt", true, productCN, 1},
		"a suffix Debian ignores":    {"other-host.pem", true, productCN, 0},
		"the same suffix, on Fedora": {"other-host.pem", false, productCN, 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := linuxStore{AnchorDir: t.TempDir(), Suffix: ".crt", SuffixOnly: tt.suffixOnly}
			if tt.file != "" {
				if err := os.WriteFile(filepath.Join(store.AnchorDir, tt.file), own.pem, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, skipped, err := trustedInStore(store, "seed", tt.commonName)
			if err != nil || len(got) != tt.want || len(skipped) != 0 {
				t.Fatalf("trustedInStore = %d, skipped %q, %v; want %d", len(got), skipped, err, tt.want)
			}
		})
	}
}

// A file that is not the product's never stops the listing; it is named instead.
func TestTrustedInStoreSkipsWhatItCannotRead(t *testing.T) {
	t.Parallel()
	store := linuxStore{AnchorDir: t.TempDir(), Suffix: ".pem"}
	want := []string{filepath.Join(store.AnchorDir, "notes.txt")}
	files := map[string]os.FileMode{"notes.txt": 0o600}
	if os.Geteuid() != 0 { // root reads every file
		files["other-host.pem"] = 0
		want = append(want, filepath.Join(store.AnchorDir, "other-host.pem"))
	}
	for name, mode := range files {
		if err := os.WriteFile(filepath.Join(store.AnchorDir, name), []byte("not a certificate"), mode); err != nil {
			t.Fatal(err)
		}
	}
	own := newCertData(t)
	if err := os.WriteFile(store.anchorPath("seed"), own.pem, 0o600); err != nil {
		t.Fatal(err)
	}
	got, skipped, err := trustedInStore(store, "seed", own.cert.Subject.CommonName)
	if err != nil || len(got) != 1 || !slices.Equal(skipped, want) {
		t.Fatalf("trustedInStore = %d, skipped %q, %v; want 1, skipped %q", len(got), skipped, err, want)
	}
	if _, _, err = trustedInStore(linuxStore{AnchorDir: filepath.Join(store.AnchorDir, "gone")}, "seed", ""); err == nil {
		t.Error("no error for a directory that cannot be read")
	}
	if os.Geteuid() == 0 {
		return
	}
	if err = os.Chmod(store.anchorPath("seed"), 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err = trustedInStore(store, "seed", ""); err == nil {
		t.Error("no error although the product's own anchor cannot be read")
	}
}
