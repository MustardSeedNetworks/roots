// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var cliProduct = Product{
	Name:         "widget",
	Repository:   "MustardSeedNetworks/widget",
	LaunchdLabel: "com.widget",
	DarwinBinary: "/usr/local/widget/widget",
}

// testCLI is a privileged verb over dataDir whose output and log are kept.
func testCLI(t *testing.T, dataDir string) (CLI, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var out, logged bytes.Buffer
	return CLI{
		Product:       cliProduct,
		Running:       "1.2.0",
		DataDir:       dataDir,
		DataDirTrust:  testDataDirTrust(t),
		SetupComplete: func() (bool, error) { return true, nil },
		DaemonHealth:  func(context.Context, string) error { return nil },
		Log:           slog.New(slog.NewTextHandler(&logged, nil)),
		Out:           &out,
		Messages: Messages{
			RunActive:       "a widget run is active; stop it and update again",
			ReplaceSettings: "run `widget update --mode check`",
			Describe:        func(s Settings) string { return "described " + string(s.Mode) },
		},
		privileged: func() bool { return true },
	}, &out, &logged
}

func writeSettingsFile(t *testing.T, dataDir, content string) {
	t.Helper()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, SettingsName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Flags are checked before the privilege, so a typo is reported as a typo
// even without root, and before anything is created.
func TestCLIValidatesFlagsBeforePrivilege(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args Args
		want string
	}{
		{"scheduled with mode", Args{Scheduled: true, ModeSet: true, Mode: ModeCheck}, "--scheduled takes no other flag"},
		{"scheduled with source", Args{Scheduled: true, SourceSet: true, Source: "github"}, "--scheduled takes no other flag"},
		{"unknown mode", Args{ModeSet: true, Mode: "sometimes"}, "--mode"},
		{"empty mode", Args{ModeSet: true}, "--mode"},
		{"relative source", Args{SourceSet: true, Source: "releases"}, "--source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dataDir := filepath.Join(t.TempDir(), "data")
			c, _, _ := testCLI(t, dataDir)
			c.privileged = func() bool { return false }
			err := c.Run(t.Context(), tc.args)
			if err == nil || errors.Is(err, ErrNotPrivileged) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Run = %v, want an error naming %q", err, tc.want)
			}
			if _, statErr := os.Lstat(dataDir); !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("the data directory was created: %v", statErr)
			}
		})
	}
}

func TestCLIRefusesWithoutPrivilege(t *testing.T) {
	t.Parallel()
	c, _, _ := testCLI(t, filepath.Join(t.TempDir(), "data"))
	c.privileged = func() bool { return false }
	if err := c.Run(t.Context(), Args{ModeSet: true, Mode: ModeOff}); !errors.Is(err, ErrNotPrivileged) {
		t.Fatalf("Run = %v, want ErrNotPrivileged", err)
	}
}

func TestCLIConfigureCreatesTheDataDirAndSaves(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "var", "data")
	c, out, logged := testCLI(t, dataDir)
	source := filepath.Join(t.TempDir(), "releases")
	if err := c.Run(t.Context(), Args{ModeSet: true, Mode: ModeAutomatic, SourceSet: true, Source: source}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	info, err := os.Stat(dataDir)
	if err != nil {
		t.Fatalf("data directory: %v", err)
	}
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o700 {
		t.Errorf("data directory mode = %o, want 700", perm)
	}
	settings, err := LoadSettings(dataDir)
	if err != nil || settings.Mode != ModeAutomatic || settings.Source != source {
		t.Errorf("saved settings = %+v, %v", settings, err)
	}
	if got := out.String(); got != "described automatic\n" {
		t.Errorf("output = %q", got)
	}
	if log := logged.String(); !strings.Contains(log, "event=update.settings_changed") || !strings.Contains(log, "user=cli") {
		t.Errorf("log = %q", log)
	}
}

// An existing data directory is used as it is, never re-permissioned.
func TestCLILeavesAnExistingDataDirAlone(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix modes")
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dataDir, 0o750); err != nil {
		t.Fatal(err)
	}
	c, _, _ := testCLI(t, dataDir)
	if err := c.Run(t.Context(), Args{ModeSet: true, Mode: ModeOff}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	info, err := os.Stat(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o750 {
		t.Errorf("data directory mode = %o, want it left at 750", perm)
	}
}

func TestCLIConfigureReplacesUnreadableSettings(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"sometimes"}`)
	c, _, logged := testCLI(t, dataDir)
	if err := c.Run(t.Context(), Args{ModeSet: true, Mode: ModeCheck}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if settings, err := LoadSettings(dataDir); err != nil || settings.Mode != ModeCheck {
		t.Errorf("saved settings = %+v, %v", settings, err)
	}
	if !strings.Contains(logged.String(), "event=update.settings_replaced") {
		t.Errorf("log = %q", logged.String())
	}
}

func TestCLIManualRefusesUnusableSettings(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"sometimes"}`)
	c, _, _ := testCLI(t, dataDir)
	err := c.Run(t.Context(), Args{})
	if err == nil || !strings.Contains(err.Error(), c.Messages.ReplaceSettings) {
		t.Fatalf("Run = %v, want the way to replace the settings", err)
	}
	if _, found, _ := PendingRequest(dataDir); found {
		t.Error("an install request was left behind")
	}
}

// A manual install that cannot even build its updater (the test binary was
// not installed by a release package) still answers its request and records
// the failure.
func TestCLIManualTakesTheRequestWhenTheUpdaterCannotBeBuilt(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "data")
	c, _, _ := testCLI(t, dataDir)
	if err := c.Run(t.Context(), Args{}); err == nil {
		t.Fatal("Run succeeded from a test binary")
	}
	if _, found, err := PendingRequest(dataDir); found || err != nil {
		t.Errorf("request left pending (%v)", err)
	}
	st, found, err := LoadStatus(dataDir)
	if err != nil || !found || st.Outcome != OutcomeFailed {
		t.Errorf("status = %+v, %v, %v; want a failed outcome", st, found, err)
	}
}

func TestCLIScheduledWithNothingDue(t *testing.T) {
	t.Parallel()
	c, out, logged := testCLI(t, filepath.Join(t.TempDir(), "data"))
	if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("output = %q", out.String())
	}
	if !strings.Contains(logged.String(), "reason=not_due") {
		t.Errorf("log = %q", logged.String())
	}
}

// A scheduled install that finds a run holding the lock records that and
// stops before any network call.
func TestCLIScheduledWaitsForARun(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SaveSettings(dataDir, Settings{Mode: ModeAutomatic}); err != nil {
		t.Fatal(err)
	}
	release, err := NewRunGuard(dataDir).Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	c, _, logged := testCLI(t, dataDir)
	if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	st, found, err := LoadStatus(dataDir)
	if err != nil || !found || st.Outcome != OutcomeRunActive {
		t.Errorf("status = %+v, %v, %v; want run_active", st, found, err)
	}
	if !strings.Contains(logged.String(), "reason=run_active") {
		t.Errorf("log = %q", logged.String())
	}
	req, found, err := PendingRequest(dataDir)
	if err != nil || !found || req.Action != ActionInstall || req.By != "widget (scheduled)" {
		t.Fatalf("request = %+v, %v, %v; want the scheduled install kept", req, found, err)
	}

	// A second scheduled run during the same run finds the request and keeps
	// it as it was.
	if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	again, found, err := PendingRequest(dataDir)
	if err != nil || !found || again != req {
		t.Errorf("request after a second run = %+v, %v, %v; want %+v", again, found, err, req)
	}
}

// Only the automatic mode keeps a blocked install: in check mode nothing was
// due, and an administrator's own request is left exactly as written.
func TestCLIScheduledKeepsOnlyAnAutomaticInstall(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		mode    Mode
		pending *Request
	}{
		{name: "check mode", mode: ModeCheck},
		{name: "an administrator's request", mode: ModeAutomatic, pending: &Request{Action: ActionInstall, By: "admin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dataDir := filepath.Join(t.TempDir(), "data")
			if err := os.Mkdir(dataDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := SaveSettings(dataDir, Settings{Mode: tc.mode}); err != nil {
				t.Fatal(err)
			}
			if tc.pending != nil {
				if err := SaveRequest(dataDir, *tc.pending); err != nil {
					t.Fatal(err)
				}
			}
			release, err := NewRunGuard(dataDir).Acquire()
			if err != nil {
				t.Fatal(err)
			}
			defer release()

			c, _, _ := testCLI(t, dataDir)
			if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			req, found, err := PendingRequest(dataDir)
			switch {
			case err != nil:
				t.Fatal(err)
			case tc.pending == nil && found:
				t.Errorf("request %+v written", req)
			case tc.pending != nil && (!found || req.By != tc.pending.By):
				t.Errorf("request = %+v, %v; want the administrator's kept", req, found)
			}
		})
	}
}

// A manual install answers a kept scheduled request: it replaces it with its
// own, which the install takes, and never writes a scheduled one.
func TestCLIManualClearsAKeptScheduledInstall(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SaveRequest(dataDir, Request{Action: ActionInstall, By: "widget (scheduled)"}); err != nil {
		t.Fatal(err)
	}
	c, _, _ := testCLI(t, dataDir)
	if err := c.Run(t.Context(), Args{}); err == nil {
		t.Fatal("Run succeeded from a test binary")
	}
	if req, found, err := PendingRequest(dataDir); found || err != nil {
		t.Errorf("request %+v left pending (%v)", req, err)
	}
}

func TestOutcomeLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ running, installed, held, want string }{
		{"1.2.0", "1.3.0", "", "Updated to 1.3.0."},
		{"1.2.0", "1.3.0", "1.3.0", "Updated to 1.3.0, overriding the rollback hold on it."},
		{"1.2.0", "1.3.1", "1.3.0", "Updated to 1.3.1."},
		{"1.3.0", "1.2.0", "", "Rolled back to 1.2.0."},
	} {
		if got := outcomeLine(tc.running, tc.installed, tc.held); got != tc.want {
			t.Errorf("outcomeLine(%q, %q, %q) = %q, want %q", tc.running, tc.installed, tc.held, got, tc.want)
		}
	}
}

func TestCheckBuild(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want, version, hash string
		ok                        bool
	}{
		{"match", "1.3.0", "1.3.0", "abc", true},
		{"leading v", "1.3.0", "v1.3.0", "abc", true},
		{"other version", "1.3.0", "1.2.0", "abc", false},
		{"no web UI", "1.3.0", "1.3.0", "", false},
	} {
		if err := CheckBuild(tc.want, tc.version, tc.hash); (err == nil) != tc.ok {
			t.Errorf("%s: CheckBuild = %v", tc.name, err)
		}
	}
}

func TestRunActiveErrorKeepsTheSentinel(t *testing.T) {
	t.Parallel()
	err := error(runActiveError{message: "a widget run is active"})
	if !errors.Is(err, ErrRunActive) || err.Error() != "a widget run is active" {
		t.Errorf("runActiveError = %q, Is(ErrRunActive) = %v", err, errors.Is(err, ErrRunActive))
	}
}
