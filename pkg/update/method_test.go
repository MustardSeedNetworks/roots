// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// widget is a product that exists only in these tests.
var widget = update.Product{
	Name:         "widget",
	Repository:   "MustardSeedNetworks/widget",
	LaunchdLabel: "com.widget",
	DarwinBinary: "/usr/local/widget/widget",
}

// owns answers dpkg -S / rpm -qf as if the named package manager owned the
// binary.
func owns(manager string) update.Runner {
	return func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if name == manager {
			return []byte("widget: /usr/bin/widget\n"), nil
		}
		return nil, errors.New("not owned")
	}
}

// The asset each install takes must be the name the release publishes
// (checked against seed v0.297.5's and niac v0.149.10's asset lists).
func TestDetectPicksTheInstallMethodAndItsAsset(t *testing.T) {
	for _, tc := range []struct {
		name      string
		run       update.Runner
		goos, exe string
		goarch    string
		wantName  string
		wantAsset string
	}{
		{"deb", owns("dpkg"), "linux", "/usr/bin/widget", "amd64", "deb", "widget_0.28.0_amd64.deb"},
		{"deb arm64", owns("dpkg"), "linux", "/usr/bin/widget", "arm64", "deb", "widget_0.28.0_arm64.deb"},
		{"rpm", owns("rpm"), "linux", "/usr/bin/widget", "amd64", "rpm", "widget-0.28.0-1.x86_64.rpm"},
		{"rpm arm64", owns("rpm"), "linux", "/usr/bin/widget", "arm64", "rpm", "widget-0.28.0-1.aarch64.rpm"},
		{"macos", owns(""), "darwin", "/usr/local/widget/widget", "arm64", "macos", "widget-0.28.0-darwin-arm64.pkg"},
		{"windows", owns(""), "windows", `C:\widget\widget.exe`, "amd64", "windows", "widget-0.28.0-windows-amd64.zip"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := update.Detect(t.Context(), tc.run, widget, tc.goos, tc.exe, "1.0.0")
			if err != nil {
				t.Fatalf("Detect: %v", err)
			}
			asset, err := m.Asset("0.28.0", tc.goarch)
			if err != nil {
				t.Fatalf("Asset: %v", err)
			}
			if m.Name() != tc.wantName || asset != tc.wantAsset {
				t.Fatalf("Detect = %s %s; want %s %s", m.Name(), asset, tc.wantName, tc.wantAsset)
			}
		})
	}
}

func TestDetectRefusesAnIncompleteProduct(t *testing.T) {
	for _, p := range []update.Product{
		{},
		{Name: "Widget", Repository: "r", LaunchdLabel: "l", DarwinBinary: "b"},
		{Name: "widget", LaunchdLabel: "l", DarwinBinary: "b"},
		{Name: "widget", Repository: "r"},
	} {
		if _, err := update.Detect(t.Context(), owns("dpkg"), p, "linux", "/usr/bin/widget", "1.0.0"); err == nil {
			t.Errorf("Detect accepted %+v", p)
		}
	}
}

// launchd stands in for the system's: it starts a daemon that fails again after
// its restart interval, for as long as it knows the daemon.
type launchd struct {
	mu              sync.Mutex // timers start and end the daemon
	loaded, running bool
	fails           bool          // the daemon ends as soon as it is started
	interval        time.Duration // between two starts of a failing daemon
	exit            time.Duration // how long the daemon takes to end
	stuck           bool          // bootout does not get rid of it
	ending          bool          // bootout was told, and the daemon has yet to end
	unreachable     bool          // it answers nothing
	installFails    bool
	starts          int
	calls           []string
	pending         *time.Timer
}

// start runs the daemon; the caller holds mu.
func (l *launchd) start() {
	l.starts++
	l.running = !l.fails
	if l.pending != nil {
		l.pending.Stop()
	}
	if l.fails {
		l.pending = time.AfterFunc(l.interval, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.loaded {
				l.start()
			}
		})
	}
}

func (l *launchd) run(_ context.Context, name string, args ...string) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unreachable {
		return nil, errors.New("exit status 1")
	}
	call := name + " " + strings.Join(args, " ")
	if args[0] != "print" {
		l.calls = append(l.calls, call)
	}
	missing := func() ([]byte, error) {
		return []byte("Could not find service \"com.widget\" in domain for system"), errors.New("exit status 113")
	}
	switch call {
	case "launchctl print system/com.widget":
		if !l.loaded {
			return missing()
		}
		state := "running"
		if l.ending {
			state = "SIGTERMed"
		}
		return fmt.Appendf(nil, "\tstate = %s\n\truns = %d\n\t\tstate = active\n", state, l.starts), nil
	case "launchctl bootout system/com.widget":
		if !l.loaded {
			return missing()
		}
		if l.stuck {
			return nil, errors.New("exit status 36")
		}
		l.ending = true
		time.AfterFunc(l.exit, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.loaded, l.running, l.ending = false, false, false
		})
	case "launchctl bootstrap system /Library/LaunchDaemons/com.widget.plist":
		if l.loaded {
			return nil, errors.New("exit status 5")
		}
		l.loaded = true
		l.start()
	case "launchctl kickstart system/com.widget":
		if !l.loaded {
			return missing()
		}
		if !l.running {
			l.start()
		}
	}
	if name == "installer" && l.installFails {
		return nil, errors.New("exit status 1")
	}
	return nil, nil
}

func (l *launchd) method(t *testing.T) update.Method {
	t.Helper()
	m, err := update.Detect(t.Context(), l.run, widget, "darwin", widget.DarwinBinary, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// macOS installs the signed package with the system installer, which runs
// the package's own scripts; the daemon is addressed by its launchd label.
func TestDarwinInstallsThePackage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := &launchd{loaded: true, running: true, exit: 3 * time.Second}
		m := l.method(t)
		for _, step := range []func() error{
			func() error { return m.Stop(t.Context()) },
			func() error { return m.Apply(t.Context(), "/tmp/w.pkg") },
			func() error { return m.Reapply(t.Context(), "/tmp/old.pkg") },
			func() error { return m.Start(t.Context()) },
			func() error { return m.Start(t.Context()) }, // as after a package that loads its daemon
		} {
			if err := step(); err != nil {
				t.Fatal(err)
			}
		}
		want := []string{
			"launchctl bootout system/com.widget",
			"installer -pkg /tmp/w.pkg -target /",
			"installer -pkg /tmp/old.pkg -target /",
			"launchctl bootstrap system /Library/LaunchDaemons/com.widget.plist",
			"launchctl kickstart system/com.widget",
			"launchctl kickstart system/com.widget",
		}
		if !slices.Equal(l.calls, want) {
			t.Fatalf("calls = %q; want %q", l.calls, want)
		}
		if !l.running || l.starts != 1 {
			t.Errorf("running = %v after %d starts, want one", l.running, l.starts)
		}
	})
}

func TestDetectRefusesAnUnownedBinary(t *testing.T) {
	for _, tc := range []struct{ name, goos, exe string }{
		{"linux build tree", "linux", "/home/op/widget/bin/widget"},
		{"macos outside the package prefix", "darwin", "/Users/op/widget"},
		{"unsupported platform", "freebsd", "/usr/local/bin/widget"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := update.Detect(t.Context(), owns(""), widget, tc.goos, tc.exe, "1.0.0")
			if !errors.Is(err, update.ErrUnsupportedInstall) {
				t.Fatalf("Detect = %v; want ErrUnsupportedInstall", err)
			}
		})
	}
}

func TestRestartsReadsTheServiceManager(t *testing.T) {
	for _, tc := range []struct {
		name, goos, exe string
		output          string
		want            int
	}{
		{"systemd", "linux", "/usr/bin/widget", "3\n", 3},
		{"launchd", "darwin", "/usr/local/widget/widget", "system/com.widget = {\n\tactive count = 1\n\truns = 7\n}\n", 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(_ context.Context, name string, _ ...string) ([]byte, error) {
				if name == "dpkg" || name == "systemctl" || name == "launchctl" {
					return []byte(tc.output), nil
				}
				return nil, errors.New("not owned")
			}
			m, err := update.Detect(t.Context(), run, widget, tc.goos, tc.exe, "1.0.0")
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.Restarts(t.Context())
			if err != nil || got != tc.want {
				t.Fatalf("Restarts = %d, %v; want %d", got, err, tc.want)
			}
		})
	}
}

// A deliberate start must not be refused by the unit's start-rate limit,
// which an update that rolls back would otherwise exceed.
func TestSystemdStartClearsTheStartLimit(t *testing.T) {
	var calls []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	m, err := update.Detect(t.Context(), run, widget, "linux", "/usr/bin/widget", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	calls = nil
	if err = m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"systemctl reset-failed widget", "systemctl start widget",
		"systemctl show --property=NeedDaemonReload,MainPID widget",
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("Start ran %v; want %v", calls, want)
	}
}

// An unattended update must never stop at a debconf question.
func TestDebInstallIsNoninteractive(t *testing.T) {
	var calls []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	m, err := update.Detect(t.Context(), run, widget, "linux", "/usr/bin/widget", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	calls = nil
	if err = m.Apply(t.Context(), "/tmp/w.deb"); err != nil {
		t.Fatal(err)
	}
	want := []string{"env DEBIAN_FRONTEND=noninteractive dpkg -i /tmp/w.deb"}
	if !slices.Equal(calls, want) {
		t.Fatalf("Apply ran %v; want %v", calls, want)
	}
}

// The daemon an update has to stop may be the one that does not start. launchd
// must not start it again while the update replaces its files and state,
// whenever in the restart interval the stop falls.
func TestDarwinStopKeepsAFailingDaemonDown(t *testing.T) {
	for _, interval := range []time.Duration{5 * time.Second, 30 * time.Second} {
		for _, at := range []time.Duration{0, interval / 2, interval - time.Millisecond, interval, interval + time.Millisecond} {
			t.Run(interval.String()+" at "+at.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					l := &launchd{fails: true, interval: interval, exit: time.Second}
					m := l.method(t)
					if err := m.Start(t.Context()); err != nil {
						t.Fatal(err)
					}
					time.Sleep(at)
					synctest.Wait()
					if err := m.Stop(t.Context()); err != nil {
						t.Fatal(err)
					}
					starts := l.starts
					time.Sleep(2 * interval)
					synctest.Wait()
					if l.starts != starts {
						t.Errorf("launchd started it %d times after the stop", l.starts-starts)
					}
				})
			})
		}
	}
}

// A daemon can take its time to end, and nothing of its may be touched before.
func TestDarwinStopWaitsForTheDaemonToEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := &launchd{loaded: true, running: true, exit: 45 * time.Second}
		if err := l.method(t).Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if l.running {
			t.Error("Stop returned while the daemon runs")
		}
	})
}

// An update that fails before it starts a release leaves launchd with the
// daemon all the same, and one that cannot stop it leaves the data alone.
func TestDarwinFailedUpdateLeavesTheDaemonLoaded(t *testing.T) {
	for name, tc := range map[string]struct {
		launchd   *launchd
		wantErr   string
		installed bool // whether the installer ran
	}{
		"it does not stop":    {&launchd{stuck: true}, "launchctl bootstrap system", false},
		"nothing can go on":   {&launchd{installFails: true}, "exit status 1", true},
		"it stops in a while": {&launchd{installFails: true, exit: 45 * time.Second}, "exit status 1", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			synctest.Test(t, func(t *testing.T) {
				l := tc.launchd
				l.loaded, l.running = true, true
				f.updater.Method = l.method(t)
				_, err := f.updater.Run(t.Context())
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Run = %v, want an error with %q", err, tc.wantErr)
				}
				if !l.loaded || !l.running {
					t.Errorf("loaded = %v, running = %v after the failure, want both", l.loaded, l.running)
				}
				ran := slices.ContainsFunc(l.calls, func(call string) bool { return strings.HasPrefix(call, "installer") })
				if ran != tc.installed {
					t.Errorf("calls = %q, want an install: %v", l.calls, tc.installed)
				}
				if got := f.read(t, "widget.db"); got != "results" {
					t.Errorf("widget.db = %q, want it as it was", got)
				}
			})
		})
	}
}

// launchd forgets a daemon it unloads once that has ended, however long it takes. If
// that is after the updater gave up, or the updater was killed in a slow copy, the
// next run gives launchd the daemon again.
func TestDarwinTheNextRunLoadsTheDaemonAgain(t *testing.T) {
	const slow = 10 * time.Minute
	for name, tc := range map[string]struct {
		back  bool // a rollback, not an update
		exit  time.Duration
		early bool // the next run comes while the daemon is still ending
		cut   bool // the updater is killed while it copies the data
	}{
		"an update":                          {exit: slow},
		"an update, the next run too early":  {exit: slow, early: true},
		"an update that is killed":           {exit: time.Second, cut: true},
		"a rollback":                         {exit: slow, back: true},
		"a rollback, the next run too early": {exit: slow, back: true, early: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			var before []string
			synctest.Test(t, func(t *testing.T) {
				l := &launchd{loaded: true, running: true}
				f.updater.Method = l.method(t)
				f.updater.Health = func(context.Context, string) error { return nil }
				if tc.back {
					if _, err := f.updater.Run(t.Context()); err != nil {
						t.Fatal(err)
					}
					f.updater.Running = "0.29.0"
					requestRollback(t, f.dataDir)
				}
				before, l.exit = f.leftovers(t), tc.exit
				if tc.cut {
					before = []string{rollbackFolder} // the record that an update began
					update.SetCopied(f.updater, func() {
						l.unreachable = true // nothing deferred runs in a program that is killed
						panic(powerCut{})
					})
				}
				cut := cutAt(t, f.updater, func() {})
				l.unreachable = false
				update.SetCopied(f.updater, nil)
				if cut != tc.cut {
					t.Fatalf("cut = %v, want %v", cut, tc.cut)
				}
				f.updater.Source = fakeSource{latest: "v" + f.updater.Running}
				next := func() {
					t.Helper()
					if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrNotNewer) {
						t.Fatalf("the next run = %v, want ErrNotNewer", err)
					}
				}
				if tc.early {
					next()
				}
				time.Sleep(slow)
				synctest.Wait()
				if l.loaded {
					t.Fatal("launchd still has the daemon, so there is nothing to test")
				}
				next()
				if !l.loaded || !l.running {
					t.Errorf("loaded = %v, running = %v after the next run", l.loaded, l.running)
				}
			})
			if left := f.leftovers(t); !slices.Equal(left, before) || f.unfinished() {
				t.Errorf("left behind %v, before it was %v", left, before)
			}
		})
	}
}

// Settling under a release installed since leaves launchd with the daemon, even
// if that release does not come up or the data cannot be put back.
func TestDarwinALaterReleaseIsLoaded(t *testing.T) {
	for name, tc := range map[string]struct{ healthy, copyLost bool }{
		"it comes up":         {healthy: true},
		"it does not come up": {},
		"the copy is lost":    {copyLost: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			if !cutAt(t, f.updater, f.onceInstalling) {
				t.Fatal("the update was not cut short")
			}
			writeFile(t, filepath.Join(f.dataDir, update.MixedName), "{}")
			if tc.copyLost {
				copies, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "state"))
				if err != nil || len(copies) != 1 || os.RemoveAll(copies[0]) != nil {
					t.Fatalf("the state copy is in %v, %v", copies, err)
				}
			}
			synctest.Test(t, func(t *testing.T) {
				l := &launchd{} // the cut-off update took it out
				f.updater.Method, f.updater.Running = l.method(t), "0.30.0"
				f.updater.HealthTimeout = time.Second
				f.updater.Health = func(context.Context, string) error {
					if tc.healthy && l.running {
						return nil
					}
					return errors.New("not up")
				}
				if _, err := f.updater.Run(t.Context()); errors.Is(err, update.ErrSuperseded) != tc.healthy {
					t.Errorf("Run = %v, but the release is healthy: %v", err, tc.healthy)
				}
				if !l.loaded {
					t.Errorf("launchd does not have the daemon; calls %q", l.calls)
				}
			})
		})
	}
}

func TestDarwinStopOfADaemonLaunchdDoesNotKnow(t *testing.T) {
	if err := (&launchd{}).method(t).Stop(t.Context()); err != nil {
		t.Errorf("Stop = %v, want none: it is not running", err)
	}
}

func TestDarwinStopSaysWhenTheDaemonStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := (&launchd{loaded: true, running: true, stuck: true}).method(t)
		if err := m.Stop(t.Context()); err == nil || !strings.Contains(err.Error(), "still runs") {
			t.Errorf("Stop = %v, want that launchd still runs it", err)
		}
	})
}
