// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

const (
	rpmUpgrade   = "rpm -U --replacepkgs --define _pkgverify_level digest "
	rpmDowngrade = "rpm -U --replacepkgs --oldpackage --define _pkgverify_level digest "
)

// strictRPM is a system that takes no package without a signature of rpm's own kind, unless
// it is told that the checksums are enough. It returns the packages it was given to install.
func strictRPM(t *testing.T, f *fixture) *[]string {
	t.Helper()
	var installs []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		command := strings.Join(append([]string{name}, args...), " ")
		switch {
		case name == "dpkg":
			return nil, errors.New("not owned")
		case strings.Contains(command, "NeedDaemonReload"):
			return []byte("NeedDaemonReload=no\nMainPID=0\n"), nil
		case strings.Contains(command, "LoadState"):
			return []byte("LoadState=loaded\nActiveState=active\n"), nil
		case strings.Contains(command, "NRestarts"):
			return []byte("0\n"), nil
		case !strings.HasPrefix(command, "rpm -U"):
			return nil, nil
		}
		installs = append(installs, command)
		onlyOurs(t, filepath.Dir(args[len(args)-1]))
		if !slices.Contains(args, "_pkgverify_level digest") {
			return []byte("does not verify: no signature\n"), errors.New("exit status 2")
		}
		tag, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			return nil, err
		}
		writeFile(t, filepath.Join(f.dataDir, "installed"), string(tag))
		return nil, nil
	}
	method, err := update.Detect(t.Context(), run, widget, "linux", "/usr/bin/widget", "0.28.0")
	if err != nil {
		t.Fatal(err)
	}
	f.updater.Method = method
	update.SetPackageLocks(f.updater, func() []string { return nil })
	return &installs
}

// onlyOurs checks the folder of a package and the one above it, the updater's own. The package
// is not verified again right before rpm reads it, so nobody else may have been able to
// change it since.
func onlyOurs(t *testing.T, release string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return // rpm is not there, and a mode says nothing
	}
	for _, dir := range []string{release, filepath.Dir(release)} {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("rpm installs from a folder that others can use: %s %v, %v", dir, info, err)
		}
	}
}

// asInstalled are the commands without the folder of the package.
func asInstalled(commands []string) (short []string) {
	for _, command := range commands {
		at := strings.LastIndex(command, " ") + 1
		short = append(short, command[:at]+filepath.Base(command[at:]))
	}
	return short
}

// The releases are signed, and the updater checks that. Their .rpm files have no signature of
// rpm's own kind, which some systems ask for.
func TestRpmInstallsWhatTheUpdaterHasVerified(t *testing.T) {
	const older, newer = "widget-0.28.0-1.x86_64.rpm", "widget-0.29.0-1.x86_64.rpm"
	t.Run("an update and a rollback", func(t *testing.T) {
		f := newFixture(t, "0.28.0", "v0.29.0")
		installs := strictRPM(t, f)
		if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
			t.Fatalf("the update: %q, %v", got, err)
		}
		f.updater.Running = "0.29.0"
		requestRollback(t, f.dataDir)
		if got, err := f.updater.Run(t.Context()); err != nil || got != "0.28.0" {
			t.Fatalf("the rollback: %q, %v", got, err)
		}
		if want := []string{rpmUpgrade + newer, rpmDowngrade + older}; !slices.Equal(asInstalled(*installs), want) {
			t.Errorf("rpm ran %q, want %q", asInstalled(*installs), want)
		}
	})
	t.Run("an update that fails", func(t *testing.T) {
		f := newFixture(t, "0.28.0", "v0.29.0")
		f.healthy = func(version string) bool { return version == "0.28.0" }
		installs := strictRPM(t, f)
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
			t.Fatalf("Run = %v, want the update undone", err)
		}
		if want := []string{rpmUpgrade + newer, rpmDowngrade + older}; !slices.Equal(asInstalled(*installs), want) {
			t.Errorf("rpm ran %q, want %q", asInstalled(*installs), want)
		}
	})
}

// rpm is told not to ask for a signature, so nothing may come to it that the updater has not
// verified: not a release, and not the kept package of the one before.
func TestRpmGetsNothingUnverified(t *testing.T) {
	for _, tag := range []string{"v0.28.0", "v0.29.0"} {
		t.Run("an update, "+tag, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			installs := strictRPM(t, f)
			f.updater.Verifier = fakeFetcher{refuse: map[string]bool{tag: true}}
			if _, err := f.updater.Run(t.Context()); err == nil || len(*installs) != 0 {
				t.Errorf("Run = %v, and rpm ran %q", err, *installs)
			}
		})
	}
	for _, folder := range []string{"previous", "next"} {
		t.Run("a rollback, "+folder, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			installs := strictRPM(t, f)
			if _, err := f.updater.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			*installs, f.updater.Running = nil, "0.29.0"
			kept, err := filepath.Glob(filepath.Join(rollbackDir(f), folder, "*.rpm"))
			if err != nil || len(kept) != 1 {
				t.Fatalf("kept: %q, %v", kept, err)
			}
			writeFile(t, kept[0], "something else")
			requestRollback(t, f.dataDir)
			if _, err = f.updater.Run(t.Context()); err == nil || len(*installs) != 0 {
				t.Errorf("Run = %v, and rpm ran %q", err, *installs)
			}
		})
	}
	t.Run("an update that was cut off", func(t *testing.T) {
		f := newFixture(t, "0.28.0", "v0.29.0")
		if !cutAt(t, f.updater, f.onceBegun) {
			t.Fatal("not cut off")
		}
		kept, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "0.*", "*"))
		if err != nil || len(kept) != 2 {
			t.Fatalf("kept: %q, %v", kept, err)
		}
		installs := strictRPM(t, f)
		for _, path := range kept { // under rpm's names
			writeFile(t, filepath.Join(filepath.Dir(path), "widget-"+filepath.Base(filepath.Dir(path))+"-1.x86_64.rpm"), "something else")
		}
		if _, err = f.updater.Run(t.Context()); err == nil || len(*installs) != 0 {
			t.Errorf("Run = %v, and rpm ran %q", err, *installs)
		}
	})
}
