// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func wantLog(t *testing.T, f *fixture, running string) []string {
	t.Helper()
	lines, err := update.LoadUndoneLog(f.dataDir, running)
	if err != nil {
		t.Errorf("LoadUndoneLog: %v", err)
	}
	return lines
}

// The new release writes to its log and does not come up. Who asks for what it wrote
// gets that, without what the previous release wrote before and after, and without
// secrets. Nobody else does: not from the error, the status, the record or the
// updater's log.
func TestAnUndoneUpdateKeepsWhatTheServiceWrote(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	service := bytes.NewBufferString("the previous release runs\n")
	f.updater.Method = update.LoggedMethod{Method: f.method, Log: service, Stopping: "the previous release ends\n"}
	f.updater.Redact = redact.New(redact.Options{Names: []string{"receiver"}})
	var updater bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&updater, nil))
	health := f.updater.Health
	f.updater.Health = func(ctx context.Context, version string) error {
		if version != "0.29.0" {
			service.WriteString("the previous release is back\n")
			return health(ctx, version)
		}
		if !strings.Contains(service.String(), "schema") {
			service.WriteString("starting\npassword=planted-one receiver=planted-two\nauth token planted-three\n" +
				"\x1b[31mcannot read the \x07schema\x1b[0m\n\n" + strings.Repeat("long ", 200) + "\nexit 1\n")
		}
		return errors.New("no answer")
	}
	_, failed := f.updater.Run(t.Context())
	if !errors.Is(failed, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the update undone", failed)
	}
	shown := wantUndone(t, f, "0.28.0", "0.29.0")
	lines := wantLog(t, f, "0.28.0")
	if len(lines) != 5 || lines[4] != "exit 1" {
		t.Errorf("kept %q, want the last 5 lines", lines)
	}
	kept := strings.Join(lines, "\n")
	for _, bad := range []string{"planted", "previous release", "\x1b", "\x07", strings.Repeat("long ", 100)} {
		if strings.Contains(kept, bad) {
			t.Errorf("the lines have %q: %s", bad, kept)
		}
	}
	record, readErr := os.ReadFile(filepath.Join(rollbackDir(f), "undone.json"))
	page, marshalErr := json.Marshal(shown)
	if err := errors.Join(readErr, marshalErr); err != nil {
		t.Fatal(err)
	}
	for where, text := range map[string]string{
		"the error": failed.Error(), "the status": update.StatusFor(time.Now(), "0.28.0", "", failed).Error,
		"the updater's log": updater.String(), "the record": string(record), "what the page gets unasked": string(page),
	} {
		if !strings.Contains(text, "no answer") || strings.Contains(text, "schema") {
			t.Errorf("%s has the service's lines, or not the reason: %s", where, text)
		}
	}
	if got := wantLog(t, f, "0.29.0"); got != nil {
		t.Errorf("the release itself is shown %q", got)
	}

	f.updater.Source = fakeSource{latest: "v0.30.0"}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(f.dataDir, update.UndoneLogName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the lines are still there after a newer release: %v", err)
	}
}

// The lines of one failure are not shown for the next, which has none, and neither
// are those of the release that ran before.
func TestTheLogOfAnEarlierFailureIsNotShown(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	service := bytes.NewBufferString("")
	f.updater.Method = update.LoggedMethod{Method: f.method, Log: service, Stopping: "the previous release ends\n"}
	says := "one\n"
	f.healthy = func(version string) bool {
		if version != "0.28.0" {
			service.WriteString(says)
		}
		return version == "0.28.0"
	}
	for _, latest := range []string{"v0.29.0", "v0.29.0", "v0.30.0"} { // the second time on request
		f.updater.Source = fakeSource{latest: latest}
		if err := update.SaveRequest(f.dataDir, update.Request{
			Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "admin",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
			t.Fatalf("Run = %v, want the update undone", err)
		}
		if got := strings.Join(wantLog(t, f, "0.28.0"), "\n"); got != strings.TrimSpace(says) {
			t.Errorf("%s: shown %q after the release wrote %q", latest, got, says)
		}
		if _, err := os.Lstat(filepath.Join(f.dataDir, update.UndoneLogName)); errors.Is(err, os.ErrNotExist) != (says == "") {
			t.Errorf("%s: the file after the release wrote %q: %v", latest, says, err)
		}
		says = ""
	}
}

// Without the log the outcome is the same.
func TestALogThatCannotBeReadChangesNothing(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.updater.Method = update.LoggedMethod{Method: f.method, Log: &bytes.Buffer{}, Unread: errors.New("no journal")}
	f.healthy = func(version string) bool { return version != "0.29.0" }
	var updater bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&updater, nil))
	_, err := f.updater.Run(t.Context())
	if !errors.Is(err, update.ErrRolledBack) || strings.Contains(err.Error(), "no journal") {
		t.Errorf("Run = %v, want the update undone and nothing about the journal", err)
	}
	if !strings.Contains(updater.String(), "no journal") {
		t.Errorf("the updater's log does not say it: %s", updater.String())
	}
	wantUndone(t, f, "0.28.0", "0.29.0")
	if got := wantLog(t, f, "0.28.0"); got != nil {
		t.Errorf("kept %q", got)
	}
}

// Lines that JSON has to escape do not make the record unreadable.
func TestALogFullOfQuotesCanBeRead(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	service := &bytes.Buffer{}
	f.updater.Method = update.LoggedMethod{Method: f.method, Log: service}
	f.healthy = func(version string) bool {
		if version == "0.29.0" {
			service.WriteString(strings.Repeat(strings.Repeat("<", 400)+"\n", 5))
		}
		return version != "0.29.0"
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the update undone", err)
	}
	if len(wantLog(t, f, "0.28.0")) == 0 {
		t.Error("no line is left")
	}
}

// The service can write in the data directory. What it puts in the place of the lines
// is replaced, and what a link there leads to stays as it is.
func TestWhatIsInThePlaceOfTheLogIsReplaced(t *testing.T) {
	elsewhere := t.TempDir()
	target := filepath.Join(elsewhere, "file")
	for name, plant := range map[string]func(path string) error{
		"a folder":           func(path string) error { return os.MkdirAll(filepath.Join(path, "sub"), 0o700) },
		"a link to a file":   func(path string) error { return os.Symlink(target, path) },
		"a link to a folder": func(path string) error { return os.Symlink(elsewhere, path) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
				t.Fatal(err)
			}
			f := newFixture(t, "0.28.0", "v0.29.0")
			service := &bytes.Buffer{}
			f.updater.Method = update.LoggedMethod{Method: f.method, Log: service}
			place := filepath.Join(f.dataDir, update.UndoneLogName)
			planted := false
			f.healthy = func(version string) bool {
				if version == "0.28.0" { // it is back, and can do this before the lines are kept
					if err := plant(place); err != nil && !planted {
						t.Skipf("this account cannot make %s: %v", name, err)
					}
					planted = true
					return true
				}
				service.WriteString("one\n")
				return false
			}
			if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) || !planted {
				t.Fatalf("Run = %v, planted %v; want the update undone", err, planted)
			}
			if got := wantLog(t, f, "0.28.0"); len(got) == 0 || got[0] != "one" {
				t.Errorf("shown %q, want what the release wrote", got)
			}
			if info, err := os.Lstat(place); err != nil || !info.Mode().IsRegular() {
				t.Errorf("in its place is %v, %v; want a file", info, err)
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != "untouched" {
				t.Errorf("what the link leads to has %q, %v", got, err)
			}
		})
	}
}
