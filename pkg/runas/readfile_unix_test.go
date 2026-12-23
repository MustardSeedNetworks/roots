// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package runas_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/runas"
)

const readLimit = 64

func write(t *testing.T, path, body string, uid int, mode os.FileMode) string {
	t.Helper()
	if err := errors.Join(os.WriteFile(path, []byte(body), mode), os.Lchown(path, uid, -1)); err != nil {
		t.Fatal(err)
	}
	return path
}

// read fails the test when ReadFile waits.
func read(t *testing.T, path string) (string, error) {
	t.Helper()
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, err := runas.ReadFile(path, readLimit)
		done <- result{data, err}
	}()
	select {
	case got := <-done:
		return string(got.data), got.err
	case <-time.After(10 * time.Second):
		t.Fatalf("reading %s waits", path)
		return "", nil
	}
}

func TestReadFile(t *testing.T) {
	dir := t.TempDir()
	uid := os.Geteuid()
	config := write(t, filepath.Join(dir, "config"), "settings", uid, 0o600)
	link := filepath.Join(dir, "link")
	pipe := filepath.Join(dir, "pipe")
	if err := errors.Join(os.Symlink("config", link), syscall.Mkfifo(pipe, 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{config, link} {
		if got, err := read(t, path); err != nil || got != "settings" {
			t.Errorf("%s: %q, %v", path, got, err)
		}
	}
	for _, path := range []string{pipe, dir} {
		if _, err := read(t, path); !errors.Is(err, runas.ErrNotServiceFile) {
			t.Errorf("%s: %v, want ErrNotServiceFile", path, err)
		}
	}
	if _, err := read(t, filepath.Join(dir, "none", "config")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that is not there: %v", err)
	}
	if _, err := runas.ReadFile(config, -1); err == nil {
		t.Error("a negative limit was accepted")
	}
	large := write(t, filepath.Join(dir, "large"), strings.Repeat("x", readLimit+1), uid, 0o600)
	if _, err := read(t, large); err == nil {
		t.Error("a file over the limit was read")
	}
}

// Root reads what is in the account's directory, and nothing it leads to.
func TestReadFileStaysWithTheServiceAccount(t *testing.T) {
	base := install(t)
	state := mkdir(t, filepath.Join(base, "state"), serviceUID, serviceGID)
	mkdir(t, filepath.Join(state, "sub"), serviceUID, serviceGID)
	secrets := mkdir(t, filepath.Join(base, "secrets"), 0, 0)
	secret := write(t, filepath.Join(secrets, "config"), "root's own", 0, 0o600)
	shared := share(t, mkdir(t, filepath.Join(base, "shared"), 0, 0), 0o777)

	good := []string{
		write(t, filepath.Join(state, "config"), "settings", serviceUID, 0o600),
		write(t, filepath.Join(state, "edited-by-root"), "settings", 0, 0o644),
		write(t, filepath.Join(base, "alone"), "settings", serviceUID, 0o600),
		write(t, filepath.Join(shared, "config"), "settings", 0, 0o644),
		write(t, filepath.Join(secrets, "roots"), "settings", 0, 0o600),
	}
	link := func(target, name string, uid int) string {
		if err := errors.Join(os.Symlink(target, name), os.Lchown(name, uid, uid)); err != nil {
			t.Fatal(err)
		}
		return name
	}
	good = append(good, link("state", filepath.Join(base, "roots-link"), 0)+"/config",
		link("config", filepath.Join(state, "inside"), serviceUID))
	for _, path := range good {
		if got, err := read(t, path); err != nil || got != "settings" {
			t.Errorf("%s: %q, %v", path, got, err)
		}
	}

	second := filepath.Join(state, "second-name")
	pipe := filepath.Join(state, "pipe")
	if err := errors.Join(os.Link(secret, second), syscall.Mkfifo(pipe, 0o600), os.Lchown(pipe, serviceUID, serviceUID)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		link(secret, filepath.Join(state, "to-file"), serviceUID),
		link(secrets, filepath.Join(state, "to-dir"), serviceUID) + "/config",
		link(secret, filepath.Join(base, "given-away"), serviceUID),
		link(secrets, filepath.Join(base, "given-away-dir"), serviceUID) + "/config",
		link(secret, filepath.Join(shared, "to-file"), otherUID),
		write(t, filepath.Join(shared, "private"), "root's own", 0, 0o600),
		link("private", filepath.Join(shared, "to-private"), otherUID),
		second, pipe,
		write(t, filepath.Join(state, "roots-own"), "root's own", 0, 0o600),
	} {
		if got, err := read(t, path); err == nil {
			t.Errorf("%s: read %q", path, got)
		}
	}
}
