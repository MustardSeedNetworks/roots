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
		return nil, writeIn(f.dataDir, "installed", tag)
	}
	method, err := update.Detect(t.Context(), run, widget, "linux", "/usr/bin/widget", "0.28.0")
	if err != nil {
		t.Fatal(err)
	}
	f.updater.Method = method
	update.SetPackageLocks(f.updater, func() []string { return nil })
	return &installs
}

// writeIn writes a file below dir.
func writeIn(dir, name string, content []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	return errors.Join(root.WriteFile(name, content, 0o600), root.Close())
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
	for folder, name := range map[string]string{
		"previous": "widget-0.28.0-1.x86_64.rpm", "next": "widget-0.29.0-1.x86_64.rpm",
	} {
		t.Run("a rollback, "+folder, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			installs := strictRPM(t, f)
			if _, err := f.updater.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			*installs, f.updater.Running = nil, "0.29.0"
			kept := filepath.Join(folder, name)
			if _, err := os.Stat(filepath.Join(rollbackDir(f), kept)); err != nil {
				t.Fatal(err)
			}
			if err := writeIn(rollbackDir(f), kept, []byte("something else")); err != nil {
				t.Fatal(err)
			}
			requestRollback(t, f.dataDir)
			if _, err := f.updater.Run(t.Context()); err == nil || len(*installs) != 0 {
				t.Errorf("Run = %v, and rpm ran %q", err, *installs)
			}
		})
	}
	t.Run("an update that was cut off", func(t *testing.T) {
		f := newFixture(t, "0.28.0", "v0.29.0")
		if !cutAt(t, f.updater, f.onceBegun) {
			t.Fatal("not cut off")
		}
		work, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*"))
		if err != nil || len(work) != 1 {
			t.Fatalf("unfinished: %q, %v", work, err)
		}
		installs := strictRPM(t, f)
		for _, version := range []string{"0.28.0", "0.29.0"} { // under rpm's names
			kept := filepath.Join(version, "widget-"+version+"-1.x86_64.rpm")
			if err = writeIn(work[0], kept, []byte("something else")); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = f.updater.Run(t.Context()); err == nil || len(*installs) != 0 {
			t.Errorf("Run = %v, and rpm ran %q", err, *installs)
		}
	})
}

// An updater from before could install nothing on such a system and left its update open. An
// administrator has then installed the new release by hand. The next run ends the old
// update under it, and updates go on.
func TestAnUpdateThatRpmRefusedEndsUnderTheReleaseInstalledByHand(t *testing.T) {
	for _, byHand := range []string{"0.29.0", "0.30.0"} {
		t.Run(byHand, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			installs := strictRPM(t, f)
			strict := f.updater.Method
			f.updater.Method = fromBefore{strict}
			if _, err := f.updater.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "does not verify") {
				t.Fatalf("Run = %v, want both packages refused", err)
			}
			if !update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) {
				t.Fatal("nothing is unfinished")
			}
			writeFile(t, filepath.Join(f.dataDir, "installed"), "v"+byHand)
			writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved since")
			*installs, f.updater.Method, f.updater.Running = nil, strict, byHand
			if _, err := f.updater.Run(t.Context()); err != nil && !errors.Is(err, update.ErrSuperseded) {
				t.Errorf("the next run = %v", err)
			}
			for _, command := range *installs {
				if !strings.HasSuffix(command, "widget-"+byHand+"-1.x86_64.rpm") {
					t.Errorf("rpm ran %q", command)
				}
			}
			if update.Unfinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) || f.read(t, "widget.db") != "saved since" {
				t.Errorf("it is still unfinished, or the data are the old ones: %q", f.read(t, "widget.db"))
			}
			f.updater.Source = fakeSource{latest: "v0.31.0"}
			if got, err := f.updater.Run(t.Context()); err != nil || got != "0.31.0" {
				t.Errorf("the update after that: %q, %v", got, err)
			}
		})
	}
}

// fromBefore is the method of an updater that does not tell rpm that the checksums are enough.
type fromBefore struct{ update.Method }

func (fromBefore) Apply(context.Context, string) error {
	return errors.New("does not verify: no signature")
}

func (m fromBefore) Reapply(ctx context.Context, path string) error { return m.Apply(ctx, path) }
