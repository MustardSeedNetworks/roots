// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/setupcode"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// An install that never chose looks for releases on GitHub and installs
// nothing on its own (§36). The callout gate still holds it until setup.
func TestLoadSettingsDefaultsToCheck(t *testing.T) {
	got, err := update.LoadSettings(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got != update.DefaultSettings() || !got.CallsOut() || got.Automatic() || got.SourceSpec() != update.DefaultSource {
		t.Fatalf("LoadSettings with no file = %+v (source %q); want check from %q",
			got, got.SourceSpec(), update.DefaultSource)
	}
}

// The zero value is not a mode: settings left by a failed read call out
// nowhere and are refused on save.
func TestZeroSettingsCallOutNowhere(t *testing.T) {
	var zero update.Settings
	if zero.CallsOut() || zero.Automatic() || !errors.Is(zero.Validate(), update.ErrMode) {
		t.Fatalf("zero Settings: callsOut=%v automatic=%v validate=%v", zero.CallsOut(), zero.Automatic(), zero.Validate())
	}
}

func TestSaveSettingsRoundTrips(t *testing.T) {
	dir := t.TempDir()
	for _, want := range []update.Settings{
		{Mode: update.ModeAutomatic, Source: "/srv/widget-releases"},
		{Mode: update.ModeCheck, Source: "https://mirror.example/widget"},
		{Mode: update.ModeAutomatic},
		{Mode: update.ModeOff},
	} {
		if err := update.SaveSettings(dir, want); err != nil {
			t.Fatal(err)
		}
		got, err := update.LoadSettings(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("LoadSettings after SaveSettings(%+v) = %+v", want, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, update.SettingsName+".tmp")); !os.IsNotExist(err) {
		t.Fatalf("the temporary file is left behind: %v", err)
	}
}

// The file is writable by the service account and read by root, so anything
// that is not exactly the settings is refused rather than guessed at.
func TestLoadSettingsRefusesWhatItCannotTrust(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, path string)
		wantErr string
	}{
		{
			name: "unknown field",
			prepare: func(t *testing.T, path string) {
				writeFile(t, path, `{"mode":"automatic","skipVerification":true}`)
			},
			wantErr: "unknown field",
		},
		{
			name: "not JSON",
			prepare: func(t *testing.T, path string) {
				writeFile(t, path, "mode=automatic")
			},
			wantErr: "not valid",
		},
		{
			name: "oversized",
			prepare: func(t *testing.T, path string) {
				writeFile(t, path, `{"mode":"check","source":"`+strings.Repeat("a", 5000)+`"}`)
			},
			wantErr: "larger than",
		},
		{
			name: "symlink out of the data directory",
			prepare: func(t *testing.T, path string) {
				outside := filepath.Join(t.TempDir(), "secret")
				writeFile(t, outside, `{"mode":"automatic"}`)
				if err := os.Symlink(outside, path); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			},
			wantErr: "read update.json",
		},
		{
			name: "symlink within the data directory",
			prepare: func(t *testing.T, path string) {
				writeFile(t, path+".real", `{"mode":"automatic"}`)
				if err := os.Symlink(filepath.Base(path)+".real", path); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			},
			wantErr: "it is a link or not a regular file",
		},
		{
			name: "no mode",
			prepare: func(t *testing.T, path string) {
				writeFile(t, path, `{"source":"github"}`)
			},
			wantErr: "update mode must be",
		},
		{
			name: "unknown mode",
			prepare: func(t *testing.T, path string) {
				writeFile(t, path, `{"mode":"always"}`)
			},
			wantErr: "update mode must be",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.prepare(t, filepath.Join(dir, update.SettingsName))

			got, err := update.LoadSettings(dir)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("LoadSettings = %+v, %v; want an error naming %q", got, err, tc.wantErr)
			}
			if got.CallsOut() {
				t.Fatalf("LoadSettings returned updates on alongside %v", err)
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSaveSettingsRefusesAnUnknownMode(t *testing.T) {
	if err := update.SaveSettings(t.TempDir(), update.Settings{Mode: "always"}); !errors.Is(err, update.ErrMode) {
		t.Fatalf("SaveSettings(always) = %v; want ErrMode", err)
	}
}

func TestSaveSetupChoice(t *testing.T) {
	for _, tc := range []struct {
		name    string
		saved   *update.Settings
		choice  setupcode.Updates
		want    update.Settings
		wantErr error
	}{
		{name: "on", choice: setupcode.UpdatesOn, want: update.Settings{Mode: update.ModeCheck}},
		{name: "off", choice: setupcode.UpdatesOff, want: update.Settings{Mode: update.ModeOff}},
		{
			name: "on keeps the installer's automatic", choice: setupcode.UpdatesOn,
			saved: &update.Settings{Mode: update.ModeAutomatic, Source: "/srv/widget"},
			want:  update.Settings{Mode: update.ModeAutomatic, Source: "/srv/widget"},
		},
		{
			name: "on overrides an installer's off", choice: setupcode.UpdatesOn,
			saved: &update.Settings{Mode: update.ModeOff},
			want:  update.Settings{Mode: update.ModeCheck},
		},
		{
			name: "off keeps the source", choice: setupcode.UpdatesOff,
			saved: &update.Settings{Mode: update.ModeAutomatic, Source: "/srv/widget"},
			want:  update.Settings{Mode: update.ModeOff, Source: "/srv/widget"},
		},
		{name: "empty", choice: "", wantErr: setupcode.ErrUpdates},
		{name: "unknown", choice: "automatic", wantErr: setupcode.ErrUpdates},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.saved != nil {
				if err := update.SaveSettings(dir, *tc.saved); err != nil {
					t.Fatal(err)
				}
			}
			err := update.SaveSetupChoice(dir, tc.choice)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("SaveSetupChoice(%q) = %v; want %v", tc.choice, err, tc.wantErr)
			}
			if tc.wantErr != nil {
				if _, statErr := os.Stat(filepath.Join(dir, update.SettingsName)); !os.IsNotExist(statErr) {
					t.Fatalf("a refused choice wrote the settings file: %v", statErr)
				}
				return
			}
			got, err := update.LoadSettings(dir)
			if err != nil || got != tc.want {
				t.Fatalf("LoadSettings = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestShownSourceHasNoCredentials(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"": update.DefaultSource, "/srv/widget": "/srv/widget", "https://t0ken@192.0.2.1/w": "https://192.0.2.1/w",
	} {
		if got := (update.Settings{Source: source}).ShownSource(); got != want {
			t.Errorf("ShownSource(%q) = %q, want %q", source, got, want)
		}
	}
}
