// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

var starterProduct = Product{Name: "widget", LaunchdLabel: "com.widget", WindowsTask: "Widget Update"}

type exitStatus int

func (exitStatus) Error() string   { return "exit status" }
func (e exitStatus) ExitCode() int { return int(e) }

const (
	taskOn = `<?xml version="1.0" encoding="UTF-16"?>
<Task xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<Triggers><CalendarTrigger><Enabled>false</Enabled></CalendarTrigger></Triggers>
<Settings><Enabled>true</Enabled></Settings></Task>`
	taskOff = `<?xml version="1.0" encoding="UTF-16"?>
<Task xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<Triggers><CalendarTrigger><Enabled>true</Enabled></CalendarTrigger></Triggers>
<Settings><Enabled>false</Enabled></Settings></Task>`
	taskDefault = `<Task><Settings></Settings></Task>`
)

func TestStarterCheck(t *testing.T) {
	const enable = "sudo systemctl enable --now widget-update.path"
	for name, tc := range map[string]struct {
		goos    string
		answer  string
		fails   error
		noFile  bool
		state   StarterState // empty when a request may be saved
		fix     string
		log     string
		unknown bool
	}{
		"systemd, waits":    {goos: "linux", answer: "LoadState=loaded\nActiveState=active\n"},
		"systemd, missing":  {goos: "linux", answer: "LoadState=not-found\nActiveState=inactive\n", state: StarterMissing},
		"systemd, stopped":  {goos: "linux", answer: "LoadState=loaded\nActiveState=inactive\n", state: StarterOff, fix: enable},
		"systemd, masked":   {goos: "linux", answer: "LoadState=masked\nActiveState=inactive\n", state: StarterOff, fix: "sudo systemctl unmask widget-update.path && " + enable},
		"systemd, failed":   {goos: "linux", answer: "LoadState=loaded\nActiveState=failed\n", state: StarterFailed, fix: "sudo systemctl reset-failed widget-update.path widget-update.service && sudo systemctl restart widget-update.path", log: "sudo journalctl -u widget-update.path -u widget-update.service"},
		"systemd, silent":   {goos: "linux", unknown: true},
		"systemd, no bus":   {goos: "linux", fails: exitStatus(1), unknown: true},
		"launchd, loaded":   {goos: "darwin", answer: "system/com.widget.update = {\n"},
		"launchd, missing":  {goos: "darwin", fails: exitStatus(113), noFile: true, state: StarterMissing},
		"launchd, off":      {goos: "darwin", fails: exitStatus(113), state: StarterOff, fix: "sudo launchctl enable system/com.widget.update && sudo launchctl bootstrap system "},
		"launchd, no reply": {goos: "darwin", fails: exitStatus(1), unknown: true},
		"task, enabled":     {goos: "windows", answer: taskOn},
		"task, by default":  {goos: "windows", answer: taskDefault},
		"task, missing":     {goos: "windows", noFile: true, state: StarterMissing},
		"task, disabled":    {goos: "windows", answer: taskOff, state: StarterOff, fix: `schtasks /Change /TN "Widget Update" /ENABLE`},
		"task, disabled, with an author in the console's encoding": {goos: "windows", answer: strings.Replace(taskOff, "<Triggers>", "<RegistrationInfo><Author>PC\\M\x81ller</Author></RegistrationInfo><Triggers>", 1), state: StarterOff, fix: `schtasks /Change /TN "Widget Update" /ENABLE`},
		"task, no reply": {goos: "windows", fails: exitStatus(1), unknown: true},
		"task, no XML":   {goos: "windows", answer: "ERROR", unknown: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if !tc.noFile {
				writeEmpty(t, filepath.Join(dir, "com.widget.update.plist"))
				writeEmpty(t, filepath.Join(dir, "Tasks", "Widget Update"))
			}
			var logged bytes.Buffer
			s := NewStarter(starterProduct, slog.New(slog.NewTextHandler(&logged, nil)))
			s.goos, s.jobs, s.system = tc.goos, dir, func() (string, error) { return dir, nil }
			s.run = func(ctx context.Context, program string, _ ...string) ([]byte, error) {
				if deadline, limited := ctx.Deadline(); !limited || time.Until(deadline) > askTimeout {
					t.Error("the question has no time limit")
				}
				if tc.goos != "windows" && !strings.HasPrefix(program, "/") {
					t.Errorf("%s is looked up in the PATH", program)
				}
				return []byte(tc.answer), tc.fails
			}
			for range 2 {
				err := s.Check(t.Context())
				down, refused := errors.AsType[*StarterError](err)
				if refused != (tc.state != "") || !refused && err != nil {
					t.Fatalf("Check = %v, want state %q", err, tc.state)
				}
				if refused && (down.State != tc.state || !strings.HasPrefix(down.Fix, tc.fix) || (down.Fix == "") != (tc.fix == "") || down.Log != tc.log) {
					t.Errorf("Check = %+v", down)
				}
				if refused {
					shell := map[string]securedir.Shell{"windows": securedir.ShellPowerShellAdmin}[tc.goos]
					if shell == "" {
						shell = securedir.ShellPOSIX
					}
					if (down.Fix != "") != (down.Shell == shell) {
						t.Errorf("%q is run in %q", down.Fix, down.Shell)
					}
				}
			}
			if got := strings.Count(logged.String(), "event=update.starter_unknown"); got != map[bool]int{true: 1}[tc.unknown] {
				t.Errorf("%d lines about an unusable answer: %s", got, &logged)
			}
		})
	}
}

// The next time it does not answer is news again.
func TestStarterSaysAgainThatItDoesNotKnow(t *testing.T) {
	var logged bytes.Buffer
	s := NewStarter(starterProduct, slog.New(slog.NewTextHandler(&logged, nil)))
	s.goos = "linux"
	for _, answer := range []string{"", "LoadState=loaded\nActiveState=active\n", ""} {
		s.run = func(context.Context, string, ...string) ([]byte, error) { return []byte(answer), nil }
		if err := s.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Count(logged.String(), "\n"); got != 2 {
		t.Errorf("%d lines, want 2: %s", got, &logged)
	}
}

// An empty name would look like a starter that is missing, and refuse every request.
func TestStarterWithoutAName(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		var logged bytes.Buffer
		s := NewStarter(Product{}, slog.New(slog.NewTextHandler(&logged, nil)))
		s.goos, s.jobs, s.system = goos, t.TempDir(), func() (string, error) { return t.TempDir(), nil }
		s.run = func(context.Context, string, ...string) ([]byte, error) {
			return []byte("LoadState=not-found\n"), exitStatus(113)
		}
		if err := s.Check(t.Context()); err != nil || !strings.Contains(logged.String(), "event=update.starter_unknown") {
			t.Errorf("%s: Check = %v; log %q", goos, err, &logged)
		}
	}
}

// A page that is closed says nothing about the system, and must not use up the one line.
func TestStarterWhenTheCallerGoesAway(t *testing.T) {
	var logged bytes.Buffer
	s := NewStarter(starterProduct, slog.New(slog.NewTextHandler(&logged, nil)))
	s.goos = "linux"
	ctx, leave := context.WithCancel(t.Context())
	s.run = func(asking context.Context, _ string, _ ...string) ([]byte, error) { leave(); return nil, asking.Err() }
	if err := s.Check(ctx); err != nil || logged.Len() != 0 {
		t.Errorf("Check = %v; log %q", err, &logged)
	}
	if err := s.Check(t.Context()); err != nil || !strings.Contains(logged.String(), "event=update.starter_unknown") {
		t.Errorf("the next one: Check = %v; log %q", err, &logged)
	}
}

func TestStarterStart(t *testing.T) {
	for goos, want := range map[string][]string{
		"linux": nil, "darwin": nil, "windows": {"/Run", "/TN", "Widget Update"},
	} {
		t.Run(goos, func(t *testing.T) {
			var ran []string
			broken := errors.New("access denied")
			s := NewStarter(starterProduct, slog.New(slog.DiscardHandler))
			s.goos, s.system = goos, func() (string, error) { return `C:\Windows\System32`, nil }
			s.run = func(_ context.Context, _ string, args ...string) ([]byte, error) { ran = args; return nil, broken }
			err := s.Start(t.Context())
			if !slices.Equal(ran, want) {
				t.Errorf("ran %q, want %q", ran, want)
			}
			down, failed := errors.AsType[*StarterError](err)
			if failed != (want != nil) || failed && (down.State != StarterFailed || down.Fix == "" || down.Log == "" || down.Shell == "" || !errors.Is(err, broken)) {
				t.Errorf("Start = %+v", err)
			}
		})
	}
}

func writeEmpty(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}
