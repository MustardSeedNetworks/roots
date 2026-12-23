// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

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
			m, err := update.Detect(t.Context(), tc.run, widget, tc.goos, tc.exe)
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
		if _, err := update.Detect(t.Context(), owns("dpkg"), p, "linux", "/usr/bin/widget"); err == nil {
			t.Errorf("Detect accepted %+v", p)
		}
	}
}

// macOS installs the signed package with the system installer, which runs
// the package's own scripts; the daemon is addressed by its launchd label.
func TestDarwinInstallsThePackage(t *testing.T) {
	var calls []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	m, err := update.Detect(t.Context(), run, widget, "darwin", widget.DarwinBinary)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []func() error{
		func() error { return m.Stop(t.Context()) },
		func() error { return m.Apply(t.Context(), "/tmp/w.pkg") },
		func() error { return m.Reapply(t.Context(), "/tmp/old.pkg") },
		func() error { return m.Start(t.Context()) },
	} {
		if err = step(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"launchctl kill SIGTERM system/com.widget",
		"installer -pkg /tmp/w.pkg -target /",
		"installer -pkg /tmp/old.pkg -target /",
		"launchctl kickstart system/com.widget",
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("ran %v; want %v", calls, want)
	}
}

func TestDetectRefusesAnUnownedBinary(t *testing.T) {
	for _, tc := range []struct{ name, goos, exe string }{
		{"linux build tree", "linux", "/home/op/widget/bin/widget"},
		{"macos outside the package prefix", "darwin", "/Users/op/widget"},
		{"unsupported platform", "freebsd", "/usr/local/bin/widget"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := update.Detect(t.Context(), owns(""), widget, tc.goos, tc.exe)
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
			m, err := update.Detect(t.Context(), run, widget, tc.goos, tc.exe)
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
	m, err := update.Detect(t.Context(), run, widget, "linux", "/usr/bin/widget")
	if err != nil {
		t.Fatal(err)
	}
	calls = nil
	if err = m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{"systemctl reset-failed widget", "systemctl restart widget"}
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
	m, err := update.Detect(t.Context(), run, widget, "linux", "/usr/bin/widget")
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

// The daemon an update has to stop may be the one that does not start.
// launchctl refuses to signal a daemon that is not running, and launchd can
// start it again right after that refusal.
func TestDarwinStopAcceptsADaemonThatIsDown(t *testing.T) {
	const (
		down = "system/com.widget = {\n\tstate = not running\n\truns = 7\n}"
		up   = "system/com.widget = {\n\tstate = running\n\tpid = 812\n}"
	)
	for name, tc := range map[string]struct {
		prints  []string // what launchctl print says in turn; the last one stays
		stopped bool
	}{
		"down":                       {[]string{down}, true},
		"started after the refusal":  {[]string{up, down}, true},
		"cannot be signalled at all": {[]string{up}, false},
		"cannot be seen":             {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				prints := tc.prints
				run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
					if args[0] != "print" || len(prints) == 0 {
						return nil, errors.New("exit status 3")
					}
					out := prints[0]
					if len(prints) > 1 {
						prints = prints[1:]
					}
					return []byte(out), nil
				}
				m, err := update.Detect(t.Context(), run, widget, "darwin", widget.DarwinBinary)
				if err != nil {
					t.Fatal(err)
				}
				if err = m.Stop(t.Context()); (err == nil) != tc.stopped {
					t.Errorf("Stop = %v, want accepted: %v", err, tc.stopped)
				}
			})
		})
	}
}
