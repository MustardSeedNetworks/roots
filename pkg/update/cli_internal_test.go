// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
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
		LockDir:       dataDir,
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

// A service withdraws a request when it could not start the updater. One that
// starts after all installs nothing on the strength of it.
func TestCLIScheduledAfterTheRequestWasWithdrawn(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"check"}`)
	c, _, logged := testCLI(t, dataDir)
	c.offers("v1.3.0")
	if err := SaveRequest(dataDir, Request{
		Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: time.Now(), By: "admin", Version: "1.3.0",
	}); err != nil {
		t.Fatal(err)
	}
	if _, taken, err := TakeRequest(dataDir); err != nil || !taken {
		t.Fatalf("TakeRequest = %v, %v", taken, err)
	}
	if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, attempted, err := LoadStatus(dataDir); err != nil || attempted || !strings.Contains(logged.String(), "reason=not_due") {
		t.Errorf("attempted = %v, %v; log = %q", attempted, err, logged)
	}
}

// latestSource answers one latest tag; no test here gets as far as a download.
type latestSource struct {
	tag string
	err error
}

func (s latestSource) Latest(context.Context) (string, error) { return s.tag, s.err }

func (latestSource) Open(context.Context, string, string) (io.ReadCloser, error) {
	return nil, errors.New("not used")
}

// offers makes the verb's updater see latest as the newest release.
func (c *CLI) offers(latest string) {
	c.updater = func(context.Context, string) (*Updater, error) {
		return &Updater{
			Product: c.Product, Source: latestSource{tag: latest}, Method: plainInstall{}, DataDir: c.DataDir, LockDir: c.DataDir, DataDirTrust: c.DataDirTrust,
			Running: c.Running, Log: c.Log,
		}, nil
	}
}

// automaticDuringRun is a data directory in automatic mode whose run lock a
// run holds until the returned release is called.
func automaticDuringRun(t *testing.T) (string, func()) {
	t.Helper()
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
	t.Cleanup(release)
	return dataDir, release
}

func holdRelease(t *testing.T, c CLI, version string) {
	t.Helper()
	u, err := lookAt(c.Product, c.DataDir, "", c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	dir := u.rollbackDir()
	if err := makePrivateDir(dir, c.DataDirTrust); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(dir, holdName), hold{Version: version}); err != nil {
		t.Fatal(err)
	}
}

func wantOutcome(t *testing.T, dataDir string, want Outcome) {
	t.Helper()
	if st, found, err := LoadStatus(dataDir); err != nil || !found || st.Outcome != want {
		t.Errorf("status = %+v, %v, %v; want %s", st, found, err, want)
	}
}

func wantNoRequest(t *testing.T, dataDir string) {
	t.Helper()
	if req, found, err := PendingRequest(dataDir); found || err != nil {
		t.Errorf("request = %+v, %v, %v; want none", req, found, err)
	}
}

// A scheduled install that a run blocks is kept as an automatic request
// naming the release it waits for.
func TestCLIScheduledWaitsForARun(t *testing.T) {
	t.Parallel()
	dataDir, _ := automaticDuringRun(t)
	c, _, logged := testCLI(t, dataDir)
	c.offers("v1.3.0")
	if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	wantOutcome(t, dataDir, OutcomeRunActive)
	if !strings.Contains(logged.String(), "reason=run_active") {
		t.Errorf("log = %q", logged.String())
	}
	req, found, err := PendingRequest(dataDir)
	if err != nil || !found || req.Action != ActionInstall || req.Trigger != TriggerAutomatic || req.Version != "1.3.0" {
		t.Fatalf("request = %+v, %v, %v; want an automatic install of 1.3.0 kept", req, found, err)
	}

	// A second scheduled run during the same run leaves it as it was: writing
	// the file would start the verb again.
	if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if again, _, againErr := PendingRequest(dataDir); againErr != nil || again != req {
		t.Errorf("request after a second run = %+v, %v; want %+v", again, againErr, req)
	}

	// A newer release replaces the version it names.
	c.offers("v1.4.0")
	if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Fatalf("third Run: %v", err)
	}
	if newer, _, newerErr := PendingRequest(dataDir); newerErr != nil || newer.Version != "1.4.0" {
		t.Errorf("request after 1.4.0 came out = %+v, %v", newer, newerErr)
	}
}

// During a run, an automatic install with nothing to install says why and
// keeps no request, and drops one kept earlier.
func TestCLIScheduledKeepsNothingWithoutAnUpdate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		latest string
		held   string
		kept   bool
		want   Outcome
	}{
		{name: "up to date", latest: "v1.2.0", want: OutcomeUpToDate},
		{name: "up to date, kept earlier", latest: "v1.2.0", kept: true, want: OutcomeUpToDate},
		{name: "held", latest: "v1.3.0", held: "1.3.0", want: OutcomeHeld},
		{name: "held, kept earlier", latest: "v1.3.0", held: "1.3.0", kept: true, want: OutcomeHeld},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dataDir, _ := automaticDuringRun(t)
			c, _, _ := testCLI(t, dataDir)
			c.offers(tc.latest)
			if tc.held != "" {
				holdRelease(t, c, tc.held)
			}
			if tc.kept {
				if err := SaveRequest(dataDir, Request{Action: ActionInstall, Trigger: TriggerAutomatic}); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			wantOutcome(t, dataDir, tc.want)
			wantNoRequest(t, dataDir)
		})
	}
}

// Once the run ends, a kept install is judged again: a release rolled back,
// or automatic updates switched off, in between stops it.
func TestCLIKeptInstallIsJudgedAgainAfterTheRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		between func(*testing.T, CLI)
		want    Outcome
	}{
		{"rolled back", func(t *testing.T, c CLI) { holdRelease(t, c, "1.3.0") }, OutcomeHeld},
		{"switched to check", func(t *testing.T, c CLI) {
			if err := SaveSettings(c.DataDir, Settings{Mode: ModeCheck}); err != nil {
				t.Fatal(err)
			}
		}, OutcomeRunActive}, // no further attempt was made
		{"switched off", func(t *testing.T, c CLI) {
			if err := SaveSettings(c.DataDir, Settings{Mode: ModeOff}); err != nil {
				t.Fatal(err)
			}
		}, OutcomeRunActive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dataDir, release := automaticDuringRun(t)
			c, _, _ := testCLI(t, dataDir)
			c.offers("v1.3.0")
			if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Fatalf("Run during the run: %v", err)
			}
			tc.between(t, c)
			release()
			// The updater has no install method, so an attempt would panic.
			if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Fatalf("Run after the run: %v", err)
			}
			wantOutcome(t, dataDir, tc.want)
			wantNoRequest(t, dataDir)
		})
	}
}

// A rollback that a run blocks is over: the scheduled run says so in the status
// and is no failed unit. That goes for one asked for during the lookup too.
func TestCLIScheduledRefusesARollbackDuringARun(t *testing.T) {
	t.Parallel()
	for _, meanwhile := range []bool{false, true} {
		dataDir, _ := automaticDuringRun(t)
		ask := func() error {
			return SaveRequest(dataDir, Request{
				Action: ActionRollback, Trigger: TriggerRequest, RequestedAt: time.Now(), By: "admin", Version: "1.1.0",
			})
		}
		c, _, _ := testCLI(t, dataDir)
		src := meanwhileSource{latestSource{tag: "v1.3.0"}, ask}
		if !meanwhile {
			src.meanwhile = func() error { return errors.New("a rollback looks nothing up") }
			if err := ask(); err != nil {
				t.Fatal(err)
			}
		}
		c.updater = func(context.Context, string) (*Updater, error) {
			return &Updater{Product: c.Product, Source: src, Method: plainInstall{}, DataDir: dataDir, LockDir: dataDir, Running: c.Running, Log: c.Log}, nil
		}
		if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
			t.Fatalf("meanwhile %v: Run: %v", meanwhile, err)
		}
		if req, found, err := PendingRequest(dataDir); err != nil || found {
			t.Errorf("meanwhile %v: %+v still waits (%v)", meanwhile, req, err)
		}
		if st, _, err := LoadStatus(dataDir); err != nil || st.Outcome != OutcomeRollbackRefused {
			t.Errorf("meanwhile %v: status = %+v (%v)", meanwhile, st, err)
		}
	}
}

// One refused for any other reason did not do what was asked, and the run says so.
func TestCLIScheduledFailsWhenARollbackCannotBeDone(t *testing.T) {
	t.Parallel()
	for name, req := range map[string]Request{
		"none is kept": {RequestedAt: time.Now()},
		"too old":      {RequestedAt: time.Now().Add(-time.Hour)},
	} {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		req.Action, req.Trigger, req.By, req.Version = ActionRollback, TriggerRequest, "admin", "1.1.0"
		if err := SaveRequest(dataDir, req); err != nil {
			t.Fatal(err)
		}
		c, _, _ := testCLI(t, dataDir)
		c.updater = func(context.Context, string) (*Updater, error) {
			return &Updater{Product: c.Product, DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running, Log: c.Log}, nil
		}
		if err := c.Run(t.Context(), Args{Scheduled: true}); err == nil {
			t.Errorf("%s: Run = nil; want an error", name)
		}
		if st, _, err := LoadStatus(dataDir); err != nil || st.Error == "" {
			t.Errorf("%s: status = %+v (%v); want the reason", name, st, err)
		}
		wantNoRequest(t, dataDir)
	}
}

// An administrator's request that arrives while the scheduled run looks up
// the release is never replaced by, or answered as, the automatic install.
func TestCLIScheduledLeavesARequestMadeMeanwhile(t *testing.T) {
	t.Parallel()
	for _, latest := range []string{"v1.2.0", "v1.3.0"} {
		dataDir, _ := automaticDuringRun(t)
		if err := SaveRequest(dataDir, Request{Action: ActionInstall, Trigger: TriggerAutomatic}); err != nil {
			t.Fatal(err)
		}
		c, _, _ := testCLI(t, dataDir)
		admin := Request{Action: ActionInstall, Trigger: TriggerRequest, By: "admin"}
		c.updater = func(context.Context, string) (*Updater, error) {
			src := meanwhileSource{latestSource{tag: latest}, func() error { return SaveRequest(dataDir, admin) }}
			return &Updater{Product: c.Product, Source: src, Method: plainInstall{}, DataDir: dataDir, LockDir: dataDir, Running: c.Running, Log: c.Log}, nil
		}
		if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
			t.Fatalf("%s: Run: %v", latest, err)
		}
		if req, found, err := PendingRequest(dataDir); err != nil || !found || req != admin {
			t.Errorf("%s: request = %+v, %v, %v; want the administrator's", latest, req, found, err)
		}
	}
}

// meanwhileSource runs meanwhile during the lookup.
type meanwhileSource struct {
	latestSource
	meanwhile func() error
}

func (s meanwhileSource) Latest(ctx context.Context) (string, error) {
	if err := s.meanwhile(); err != nil {
		return "", err
	}
	return s.latestSource.Latest(ctx)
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
		{name: "an administrator's request", mode: ModeAutomatic, pending: &Request{Action: ActionInstall, Trigger: TriggerRequest, By: "admin"}},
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
	if err := SaveRequest(dataDir, Request{Action: ActionInstall, Trigger: TriggerAutomatic, By: "widget (scheduled)"}); err != nil {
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

func TestManualBlockedErrorKeepsTheSentinel(t *testing.T) {
	t.Parallel()
	err := error(manualBlockedError{message: "a widget run is active"})
	if !errors.Is(err, ErrRunActive) || err.Error() != "a widget run is active" {
		t.Errorf("manualBlockedError = %q, Is(ErrRunActive) = %v", err, errors.Is(err, ErrRunActive))
	}
}

// The release workflows upload the provenance under this name. An updater that
// looks for another one refuses every release.
func TestPolicyNamesTheProvenance(t *testing.T) {
	if got := cliProduct.Policy().ProvenanceAsset; got != cliProduct.Name+"-provenance.intoto.jsonl" {
		t.Errorf("the provenance is looked for as %q", got)
	}
}

// Without knowing where the service keeps its data, every form of the verb
// stops, and an install leaves the reason where Settings shows it.
func TestCLIBlocked(t *testing.T) {
	t.Parallel()
	reason := errors.New("the settings cannot be read")
	for name, args := range map[string]Args{
		"install": {}, "scheduled": {Scheduled: true}, "after a boot": {Settle: true},
		"mode": {ModeSet: true, Mode: ModeAutomatic}, "question": {Unfinished: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, _, _ := testCLI(t, t.TempDir())
			writeSettingsFile(t, c.DataDir, `{"mode":"automatic","source":"github"}`)
			c.Blocked = reason
			c.updater = func(context.Context, string) (*Updater, error) {
				t.Error("it went on to the update")
				return nil, errors.New("unused")
			}
			if err := c.Run(t.Context(), args); !errors.Is(err, reason) || args.Unfinished != errors.Is(err, ErrCannotTell) {
				t.Errorf("Run = %v, want the reason", err)
			}
			st, saved, err := LoadStatus(c.DataDir)
			if err != nil || saved == (args.ModeSet || args.Unfinished) {
				t.Fatalf("outcome saved = %v (%v)", saved, err)
			}
			if saved && (st.Outcome != OutcomeFailed || st.Error != reason.Error()) {
				t.Errorf("outcome = %+v, want the reason", st)
			}
		})
	}
	t.Run("beside an update under way", func(t *testing.T) {
		t.Parallel()
		c, _, _ := testCLI(t, t.TempDir())
		c.Blocked = reason
		under := Status{At: time.Now().UTC(), Outcome: OutcomeUnsettled, From: "1.0.0", To: "1.1.0"}
		if err := SaveStatus(c.DataDir, under); err != nil {
			t.Fatal(err)
		}
		if err := c.Run(t.Context(), Args{Scheduled: true}); !errors.Is(err, reason) {
			t.Errorf("Run = %v, want the reason", err)
		}
		if st, _, err := LoadStatus(c.DataDir); err != nil || !reflect.DeepEqual(st, under) {
			t.Errorf("outcome = %+v, %v, want that of the update under way", st, err)
		}
	})
	t.Run("while another run holds the lock", func(t *testing.T) {
		t.Parallel()
		c, _, _ := testCLI(t, t.TempDir())
		c.Blocked = reason
		u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
		if err != nil {
			t.Fatal(err)
		}
		ended, err := u.holdRunning()
		if err != nil {
			t.Fatal(err)
		}
		defer ended()
		if err = c.Run(t.Context(), Args{Scheduled: true}); !errors.Is(err, reason) {
			t.Errorf("Run = %v, want the reason", err)
		}
		if st, saved, err := LoadStatus(c.DataDir); err != nil || saved {
			t.Errorf("outcome = %+v, %v, want none beside the other run", st, err)
		}
	})
	t.Run("after a cut that nothing can finish", func(t *testing.T) {
		t.Parallel()
		c, _, _ := testCLI(t, t.TempDir())
		c.Blocked = reason
		note := leftoverNote + " the record is damaged"
		if err := SaveStatus(c.DataDir, Status{At: time.Now().UTC(), Outcome: OutcomeFailed, From: "1.0.0", Error: note}); err != nil {
			t.Fatal(err)
		}
		for _, args := range []Args{{Settle: true}, {Scheduled: true}} {
			if err := c.Run(t.Context(), args); !errors.Is(err, reason) {
				t.Errorf("Run = %v, want the reason", err)
			}
		}
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
			t.Errorf("a repeated run = %v; the first after the boot has said it", err)
		}
		if st, _, err := LoadStatus(c.DataDir); err != nil || st.Error != reason.Error()+"\n"+note {
			t.Errorf("outcome = %+v, %v, want the reason and then the note", st, err)
		}
	})
	c, _, _ := testCLI(t, filepath.Join(t.TempDir(), "missing"))
	c.Blocked = reason
	if err := c.Run(t.Context(), Args{Scheduled: true}); !errors.Is(err, reason) {
		t.Errorf("Run = %v, want the reason", err)
	}
	if _, err := os.Stat(c.DataDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("it made the data directory: %v", err)
	}
}
