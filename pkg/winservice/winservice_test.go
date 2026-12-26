// SPDX-License-Identifier: BUSL-1.1

package winservice

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func absDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("install", "dir"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestValidate(t *testing.T) {
	t.Parallel()
	dir := absDir(t)
	tests := []struct {
		name    string
		mutate  func(*Service)
		wantErr string
	}{
		{"valid", func(*Service) {}, ""},
		{"manual start", func(s *Service) { s.StartType = StartManual }, ""},
		{"empty name", func(s *Service) { s.Name = "" }, "invalid service name"},
		{"name with a backslash", func(s *Service) { s.Name = `a\b` }, "invalid service name"},
		{"name with a slash", func(s *Service) { s.Name = "a/b" }, "invalid service name"},
		{"no install directory", func(s *Service) { s.InstallDir = "" }, "must be an absolute path"},
		{"relative install directory", func(s *Service) { s.InstallDir = "bin" }, "must be an absolute path"},
		{"unknown start type", func(s *Service) { s.StartType = 7 }, "unknown start type"},
		{"negative restart delay", func(s *Service) { s.Recovery.RestartDelay = -time.Second }, "must not be negative"},
		{"negative restart limit", func(s *Service) { s.Recovery.MaxRestarts = -1 }, "must not be negative"},
		{"environment without =", func(s *Service) { s.Environment = []string{"KEY"} }, "not KEY=value"},
		{"environment without a key", func(s *Service) { s.Environment = []string{"=value"} }, "not KEY=value"},
		{"empty environment value", func(s *Service) { s.Environment = []string{"KEY="} }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := Service{Name: "Example", Args: []string{"service", "run"}, InstallDir: dir}
			tt.mutate(&s)
			err := s.validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("validate() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestNeedsOperatorKeepsTheError(t *testing.T) {
	t.Parallel()
	if err := NeedsOperator(nil); err != nil {
		t.Errorf("NeedsOperator(nil) = %v", err)
	}
	cause := errors.New("a later version changed the data")
	if err := NeedsOperator(cause); !errors.Is(err, cause) || err.Error() != cause.Error() {
		t.Errorf("NeedsOperator() = %v, want %v as it is", err, cause)
	}
}

func TestWithin(t *testing.T) {
	t.Parallel()
	root := absDir(t)
	tests := []struct {
		name string
		path string
		want bool
	}{
		{"a file inside", filepath.Join(root, "app.exe"), true},
		{"a file in a subdirectory", filepath.Join(root, "bin", "app.exe"), true},
		{"the directory itself", root, false},
		{"a sibling sharing the prefix", root + "2" + string(filepath.Separator) + "app.exe", false},
		{"the parent", filepath.Dir(root), false},
		{"elsewhere", filepath.Join(filepath.Dir(filepath.Dir(root)), "Downloads", "app.exe"), false},
		{"escaping with ..", filepath.Join(root, "..", "evil", "app.exe"), false},
	}
	for _, tt := range tests {
		if got := within(root, tt.path); got != tt.want {
			t.Errorf("%s: within(%s, %s) = %v, want %v", tt.name, root, tt.path, got, tt.want)
		}
	}
}

func TestStateString(t *testing.T) {
	t.Parallel()
	tests := map[State]string{
		Stopped:         "Stopped",
		StartPending:    "Starting",
		StopPending:     "Stopping",
		Running:         "Running",
		ContinuePending: "Resuming",
		PausePending:    "Pausing",
		Paused:          "Paused",
		0:               "Unknown (0)",
		42:              "Unknown (42)",
	}
	for state, want := range tests {
		if got := state.String(); got != want {
			t.Errorf("State(%d).String() = %q, want %q", uint32(state), got, want)
		}
	}
}

func TestSetting(t *testing.T) {
	env := []string{"WIDGET_DATA_DIR=D:\\Widget=1", "EMPTY=", "broken"}
	for key, want := range map[string]string{
		"WIDGET_DATA_DIR": `D:\Widget=1`, "widget_data_dir": `D:\Widget=1`, "EMPTY": "", "broken": "", "OTHER": "",
	} {
		if got := Setting(env, key); got != want {
			t.Errorf("Setting(%s) = %q, want %q", key, got, want)
		}
	}
}
