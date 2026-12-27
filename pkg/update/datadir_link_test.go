// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// behindLink moves f's data into a folder that an administrator's link leads to.
func (f *fixture) behindLink(t *testing.T) (link string) {
	t.Helper()
	link, folder := linkedFolder(t)
	if err := os.CopyFS(folder, os.DirFS(f.dataDir)); err != nil {
		t.Fatal(err)
	}
	f.onFolder(folder)
	f.updater.DataDir, f.updater.LockDir = link, link
	return link
}

// Every command of a product opens the data directory this way.
func TestTheDataDirectoryBehindAnAdministratorsLink(t *testing.T) {
	link, folder := linkedFolder(t)
	root, err := update.OpenDataDir(link)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(root.WriteFile("saved", []byte("through the link"), 0o600), root.Close()); err != nil {
		t.Fatal(err)
	}
	if got, readErr := os.ReadFile(filepath.Join(folder, "saved")); readErr != nil || string(got) != "through the link" {
		t.Errorf("in the folder there is %q, %v", got, readErr)
	}
	if got, realErr := update.RealDataDir(link); realErr != nil || !sameFolder(t, got, folder) {
		t.Errorf("RealDataDir = %q, %v; want %s", got, realErr, folder)
	}
	if err = os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if _, err = update.OpenDataDir(link); err == nil || !strings.Contains(err.Error(), link) {
		t.Errorf("a link that leads nowhere: %v; want it named", err)
	}
}

func sameFolder(t *testing.T, a, b string) bool {
	t.Helper()
	first, err := os.Lstat(a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.Lstat(b)
	if err != nil {
		t.Fatal(err)
	}
	return os.SameFile(first, second)
}

// Whoever can change where the link leads could steer a privileged command.
func TestNoOtherLinkThanAnAdministratorsLinkIsFollowed(t *testing.T) {
	for name, spoil := range spoilLink {
		t.Run(name, func(t *testing.T) {
			link, folder := linkedFolder(t)
			spoil(t, link, folder)
			root, err := update.OpenDataDir(link)
			if err == nil {
				_ = root.Close()
				t.Fatal("it was followed")
			}
			t.Log(err)
			if !strings.Contains(err.Error(), link) {
				t.Errorf("OpenDataDir = %v; want %s named", err, link)
			}
			if _, err = update.RealDataDir(link); err == nil {
				t.Error("RealDataDir follows it")
			}
		})
	}
}

// The service is told the link and an update works on the folder. They must keep each
// other out all the same.
func TestTheLockBehindAnAdministratorsLink(t *testing.T) {
	link, folder := linkedFolder(t)
	for _, dirs := range [][2]string{{link, folder}, {folder, link}} {
		release, err := update.NewRunGuard(dirs[0]).Acquire()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = update.NewRunGuard(dirs[1]).Acquire(); !errors.Is(err, update.ErrRunLockHeld) {
			t.Errorf("locked through %s, Acquire through %s = %v; want ErrRunLockHeld", dirs[0], dirs[1], err)
		}
		release()
	}
}

// Wherever an update behind the link is cut off, the next start settles it there, and
// the link stays.
func TestAnUpdateBehindAnAdministratorsLink(t *testing.T) {
	for name, unhealthy := range map[string]string{"update": "", "update that fails": "0.29.0"} {
		t.Run(name, func(t *testing.T) {
			steps := 1
			for ; ; steps++ {
				f := beforeUpdate(t)
				link := f.behindLink(t)
				f.healthy = func(version string) bool { return version != unhealthy }
				count := 0
				cut := cutAt(t, f.updater, func() {
					if count++; count == steps {
						panic(powerCut{})
					}
				})
				if cut {
					f.updater.DataDir, f.updater.LockDir = link, link
					_, _ = f.updater.Run(t.Context())
				}
				if update.Unfinished(f.updater.Product, link, f.updater.DataDirTrust) {
					t.Errorf("step %d: it is still unfinished", steps)
				}
				if err := update.CheckState(f.updater.Product, link); err != nil {
					t.Errorf("step %d: %v", steps, err)
				}
				if installed := f.read(t, "installed"); !f.healthy(strings.TrimPrefix(installed, "v")) {
					t.Errorf("step %d: %s is left", steps, installed)
				}
				if info, err := os.Lstat(link); err != nil || info.IsDir() || !sameFolder(t, mustRead(t, link), f.dataDir) {
					t.Errorf("step %d: the link: %v, %v", steps, info, err)
				}
				if left := names(t, filepath.Dir(link)); left != "data " {
					t.Errorf("step %d: beside the link there is %s", steps, left)
				}
				if t.Failed() {
					t.Fatalf("cut after step %d; calls %v", steps, f.method.calls)
				}
				if !cut {
					break
				}
			}
			if steps < 6 {
				t.Fatalf("only %d steps: the test is not cutting where it thinks", steps)
			}
		})
	}
}

func mustRead(t *testing.T, link string) string {
	t.Helper()
	folder, err := update.RealDataDir(link)
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

// Where the link leads is asked once: a run ends on the folder that it began on, and
// the next one, led elsewhere, does not finish it there.
func TestAnAdministratorsLinkThatIsChanged(t *testing.T) {
	f := beforeUpdate(t)
	link := f.behindLink(t)
	other := f.anotherFolder(t)
	lead := func(folder string) {
		t.Helper()
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		makeLink(t, link, folder)
	}
	if !cutAt(t, f.updater, func() {
		if !f.unfinished() {
			return
		}
		lead(other)
		if left := names(t, other); left != "installed widget.db " {
			t.Errorf("in the other folder there is %s", left)
		}
		panic(powerCut{})
	}) {
		t.Fatal("the update was not cut off")
	}
	f.updater.DataDir, f.method.calls = link, nil
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), filepath.Base(other)) || len(f.method.calls) != 0 {
		t.Errorf("Run = %v, calls %v; want it to stop", err, f.method.calls)
	}
	if left := names(t, other); left != "installed widget.db " {
		t.Errorf("in the other folder there is %s", left)
	}

	lead(f.dataDir)
	f.updater.DataDir = link
	settle(t, f)
	if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v0.28.0 results" {
		t.Errorf("on its own folder again there is %q", got)
	}
}

// The same with folders and a link that are there: the folder is moved to another place
// after the cut and an administrator's link is put where it was.
func TestAnAdministratorsLinkThatIsNewAfterTheCut(t *testing.T) {
	link, folder := linkedFolder(t)
	for _, dir := range []string{link, folder} {
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
	}
	f := beforeUpdate(t)
	if err := os.CopyFS(link, os.DirFS(f.dataDir)); err != nil {
		t.Fatal(err)
	}
	f.onFolder(link)
	f.updater.LockDir = link
	f.cutUnderWay(t)
	if err := os.Rename(link, folder); err != nil {
		t.Fatal(err)
	}
	makeLink(t, link, folder)
	before := names(t, folder) + names(t, filepath.Dir(folder)) + names(t, filepath.Dir(link))

	verb := update.CLI{
		Product: f.updater.Product, Running: "0.28.0", DataDir: link, LockDir: link,
		DataDirTrust: f.updater.DataDirTrust, Log: slog.New(slog.DiscardHandler), Out: io.Discard,
	}
	stops := map[string]error{
		"--unfinished": verb.RunPrivileged(t.Context(), update.Args{Unfinished: true}),
		"update":       verb.RunPrivileged(t.Context(), update.Args{}),
		"--settle":     verb.RunPrivileged(t.Context(), update.Args{Settle: true}),
	}
	_, stops["Run"] = f.updater.Run(t.Context())
	for name, err := range stops {
		if err == nil || !strings.Contains(err.Error(), link+" was no link") {
			t.Errorf("%s = %v; want it to stop", name, err)
		}
	}
	if !errors.Is(stops["--unfinished"], update.ErrUnfinished) || !update.Unfinished(verb.Product, link, verb.DataDirTrust) {
		t.Error("it does not count as unfinished")
	}
	after := names(t, folder) + names(t, filepath.Dir(folder)) + names(t, filepath.Dir(link))
	if len(f.method.calls) != 0 || after != before {
		t.Errorf("calls %v, there is\n%s\nafter\n%s", f.method.calls, after, before)
	}

	if err := errors.Join(os.Remove(link), os.Rename(folder, link)); err != nil {
		t.Fatal(err)
	}
	f.onFolder(link)
	f.updater.LockDir = link
	update.SetLink(f.updater, "")
	settle(t, f)
	if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v0.28.0 results" {
		t.Errorf("with the folder back there is %q", got)
	}
}
