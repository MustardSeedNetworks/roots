// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/release"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

const (
	cutEnv     = "ROOTS_UPDATE_CUT"
	manyFiles  = 400
	disposable = "disposable.json"
	mark       = `{"from":"0.28.0","to":"0.29.0"}`
)

// halfDownload ends the process in the middle of the nth artifact.
type halfDownload struct {
	fakeFetcher

	n *int
}

func (h halfDownload) Fetch(ctx context.Context, src release.Source, tag, asset, dir string) (string, error) {
	if *h.n--; *h.n == 0 {
		_ = os.WriteFile(filepath.Join(dir, asset+".part"), []byte("half"), 0o600)
		os.Exit(0)
	}
	return h.fakeFetcher.Fetch(ctx, src, tag, asset, dir)
}

// TestUpdateThatIsCutOff is the process that TestWhatACutLeft ends.
func TestUpdateThatIsCutOff(t *testing.T) {
	where := os.Getenv(cutEnv)
	if where == "" {
		t.Skip("run by TestWhatACutLeft")
	}
	f := newFixture(t, "0.28.0", "v0.29.0")
	for n := range manyFiles {
		writeFile(t, filepath.Join(f.dataDir, fmt.Sprintf("results-%04d", n)), "results")
	}
	nth := 1
	switch where {
	case "first download":
		f.updater.Verifier = halfDownload{n: &nth}
	case "second download":
		nth = 2
		f.updater.Verifier = halfDownload{n: &nth}
	case "copy", "end of the copy":
		// The names are copied in their order.
		last := map[string]string{"copy": "results-0040", "end of the copy": "widget.db"}[where]
		update.SetCopied(f.updater, func() {
			copied := filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "state", last)
			if found, _ := filepath.Glob(copied); len(found) > 0 {
				os.Exit(0)
			}
		})
	}
	_, err := f.updater.Run(t.Context())
	t.Fatalf("Run = %v, and was not cut off", err)
}

func updateFolders(t *testing.T, f *fixture) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// A process that ends in an update leaves its folder, with a copy of the data. The
// next run removes it, and never the data.
func TestWhatACutLeft(t *testing.T) {
	for _, where := range []string{"first download", "second download", "copy", "end of the copy"} {
		t.Run(where, func(t *testing.T) {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			child := exec.CommandContext(t.Context(), exe, "-test.run=^TestUpdateThatIsCutOff$", "-test.v")
			temp := t.TempDir()
			child.Env = append(os.Environ(), cutEnv+"="+where, "TMPDIR="+temp, "TEMP="+temp, "TMP="+temp)
			if out, err := child.CombinedOutput(); err != nil {
				t.Fatalf("the update that is cut off: %v\n%s", err, out)
			}
			left, err := filepath.Glob(filepath.Join(temp, "*", "*", ".widget-update-*"))
			if err != nil || len(left) != 1 {
				t.Fatalf("the cut left %q, %v; want one folder", left, err)
			}
			f := newFixture(t, "0.28.0", "v0.28.0") // nothing is newer
			f.dataDir = filepath.Join(filepath.Dir(left[0]), "widget")
			f.updater.DataDir, f.method.dataDir = f.dataDir, f.dataDir
			f.updater.DataDirTrust = update.TestDataDirTrust(t)
			if f.unfinished() {
				t.Error("the attempt counts as begun")
			}
			_, _ = f.updater.Run(t.Context())
			if still := updateFolders(t, f); len(still) != 0 {
				t.Errorf("the next run left %q", still)
			}
			if got := f.read(t, "widget.db"); got != "results" {
				t.Errorf("widget.db = %q", got)
			}
			for n := range manyFiles {
				if got := f.read(t, fmt.Sprintf("results-%04d", n)); got != "results" {
					t.Fatalf("results-%04d = %q", n, got)
				}
			}
		})
	}
}

// scratchName is a name that the marks' writer uses on the way to name.
func scratchName(t *testing.T, name string) string {
	t.Helper()
	dir, done := t.TempDir(), make(chan error, 1)
	go func() { done <- atomicfile.WriteFile(filepath.Join(dir, name), make([]byte, 64<<20), 0o600) }()
	found := ""
	for {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.Name() != name {
				found = entry.Name()
			}
		}
		select {
		case err = <-done:
			if err != nil || found == "" {
				t.Fatalf("no scratch file was seen: %v", err)
			}
			return found
		default:
		}
	}
}

// What an undoing set aside has no mark either, and is meant to stay.
func TestDataThatWasSetAsideIsNoLeftover(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.28.0")
	var logged bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&logged, nil))
	for _, name := range []string{".widget-update-replaced-data", ".widget-update-replaced-data.new"} {
		makeFolder(t, f, name, map[string]string{"data/widget.db": "results"})
	}
	_, _ = f.updater.Run(t.Context())
	if left := updateFolders(t, f); len(left) != 2 || strings.Contains(logged.String(), "event=update.leftover") {
		t.Errorf("left %q, want both and no word about them:\n%s", left, &logged)
	}
}

func makeFolder(t *testing.T, f *fixture, name string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(f.dataDir), name)
	if err := update.MakePrivateDir(dir, f.updater.DataDirTrust); err != nil {
		t.Fatal(err)
	}
	for file, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, file), content)
	}
	return dir
}

// Only a folder that says so itself is removed. Another can hold the only whole
// copy of the data, so an administrator is told where it is.
func TestOnlyADisposableFolderIsRemoved(t *testing.T) {
	scratch := scratchName(t, disposable)
	const copied = "state/widget.db"
	for name, tc := range map[string]struct {
		files map[string]string
		gone  bool
	}{
		"marked, with a copy":         {map[string]string{disposable: mark, copied: "results"}, true},
		"marked, and removed halfway": {map[string]string{disposable: mark}, true},
		"marked, for the version that runs": {
			map[string]string{disposable: `{"from":"0.27.0","to":"0.28.0"}`, copied: "results"}, false,
		},
		"a mark without versions":                   {map[string]string{disposable: `{"from":"","to":""}`, copied: "results"}, true},
		"cut before the mark":                       {nil, true},
		"cut while the mark was written":            {map[string]string{scratch: `{"fr`}, true},
		"cut between what was stopped and the mark": {map[string]string{"asked.json": `{"down":true}`}, true},
		"cut while that was written":                {map[string]string{scratchName(t, "asked.json"): `{"do`}, true},
		"no mark, stopped before":                   {map[string]string{"asked.json": `{"down":true}`, copied: "results"}, false},
		"no mark":                                   {map[string]string{copied: "results"}, false},
		"a damaged mark":                            {map[string]string{disposable: `{"from":"0.2`, copied: "results"}, false},
		"the mark of an attempt's end":              {map[string]string{"reinstalled.json": "{}", copied: "results"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.28.0")
			var logged bytes.Buffer
			f.updater.Log = slog.New(slog.NewTextHandler(&logged, nil))
			dir := makeFolder(t, f, ".widget-update-ABC", tc.files)
			_, _ = f.updater.Run(t.Context())
			if left := updateFolders(t, f); (len(left) == 0) != tc.gone {
				t.Errorf("left %q, want it gone %v", left, tc.gone)
			}
			if tc.gone && slices.Contains(f.method.calls, "start") {
				t.Errorf("the service was started: %v", f.method.calls)
			}
			said := strings.Count(logged.String(), "event=update.leftover_kept")
			if want := map[bool]int{true: 0, false: 1}[tc.gone]; said != want || !strings.Contains(logged.String(), filepath.Base(dir)) {
				t.Errorf("the log names a folder that is kept %d times, want %d:\n%s", said, want, &logged)
			}
			if !tc.gone && tc.files[copied] != "" {
				if got, err := os.ReadFile(filepath.Join(dir, copied)); err != nil || string(got) != "results" {
					t.Errorf("the copy is %q, %v", got, err)
				}
			}
		})
	}
}

// What is outside the folder is never reached through it, or through its name. The
// check of a folder on Windows refuses one with a link in it, so there it stays.
func TestRemovingAFolderFollowsNoLink(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.28.0")
	var logged bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&logged, nil))
	elsewhere := t.TempDir()
	writeFile(t, filepath.Join(elsewhere, disposable), mark)
	writeFile(t, filepath.Join(elsewhere, "report"), "somebody's")
	dir := makeFolder(t, f, ".widget-update-ABC", map[string]string{disposable: mark})
	linked := filepath.Join(filepath.Dir(dir), ".widget-update-DEF")
	for _, link := range []string{filepath.Join(dir, "state"), linked} {
		if err := os.Symlink(elsewhere, link); err != nil {
			t.Skipf("no links here: %v", err)
		}
	}
	_, _ = f.updater.Run(t.Context())
	want, named := []string{linked}, 0
	if runtime.GOOS == "windows" {
		want, named = []string{dir, linked}, 1
	}
	if left := updateFolders(t, f); !slices.Equal(left, want) {
		t.Errorf("left %q, want %q:\n%s", left, want, &logged)
	}
	if got := strings.Count(logged.String(), "event=update.leftover_kept"); got != named {
		t.Errorf("%d folders are named, want %d:\n%s", got, named, &logged)
	}
	for _, name := range []string{disposable, "report"} {
		if _, err := os.Stat(filepath.Join(elsewhere, name)); err != nil {
			t.Errorf("behind the link: %v", err)
		}
	}
}
