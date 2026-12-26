// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// ofFormat2 rewrites a record as a later release would write it, with a field that this one
// does not know. It reports false for a file that holds no record.
func ofFormat2(t *testing.T, path, numbers string) bool {
	t.Helper()
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	whole, err := dir.ReadFile(filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	body, isObject := strings.CutPrefix(strings.TrimSpace(string(whole)), "{")
	if !isObject || !json.Valid(whole) {
		return false
	}
	head := "{" + numbers + `,"later":{"more":true}`
	if body != "}" {
		head += ","
	}
	if err = dir.WriteFile(filepath.Base(path), []byte(head+body), 0o600); err != nil {
		t.Fatal(err)
	}
	return true
}

const (
	readableFrom1 = `"format":2,"readable_from":1`
	readableFrom2 = `"format":2,"readable_from":2`
)

// After an update is undone, or a later release is taken back, this one meets what the
// later one's updater wrote. It has to finish that wherever it was cut off.
func TestARunFinishesWhatALaterReleaseBegan(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("what the updater makes of a file does not depend on the system")
	}
	for course, begin := range courses {
		t.Run(course, func(t *testing.T) {
			for stop, rewritten := 1, 0; ; stop++ {
				f := begin(t)
				if !f.cutAfter(t, stop) {
					if rewritten == 0 {
						t.Error("no record was rewritten")
					}
					return
				}
				ours := begin(t)
				ours.cutAfter(t, stop)
				for _, path := range f.records(t) {
					if ofFormat2(t, path, readableFrom1) {
						rewritten++
					}
				}
				wantErr, err := ours.again(t), f.again(t)
				want, _ := ours.ended(t)
				release, wrong := f.ended(t)
				if release != want || len(wrong) > 0 || (err == nil) != (wantErr == nil) {
					t.Errorf("step %d: %s, %q: %v; want %s: %v", stop, release, wrong, err, want, wantErr)
				}
			}
		})
	}
}

// What a later release added to a record is gone once this one writes it.
func TestSettingsOfALaterReleaseAreReadAndWrittenAsOurs(t *testing.T) {
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, update.SettingsName)
	writeFile(t, path, `{"mode":"automatic"}`)
	ofFormat2(t, path, readableFrom1)
	settings, err := update.LoadSettings(dataDir)
	if err != nil || settings.Mode != update.ModeAutomatic {
		t.Fatalf("LoadSettings = %+v, %v", settings, err)
	}
	if err = update.SaveSettings(dataDir, settings); err != nil {
		t.Fatal(err)
	}
	if got, readErr := os.ReadFile(path); readErr != nil || string(got) != `{"mode":"automatic"}`+"\n" {
		t.Errorf("saved as %s, %v; want this release's form alone", got, readErr)
	}
	if left := unread(t, dataDir); len(left) > 0 {
		t.Errorf("%v was set aside, and could be read", left)
	}
}

// unread are the files that were set aside in dir, by name.
func unread(t *testing.T, dir string) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*"+fileformat.UnreadMark+"*"))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		found[filepath.Base(path)] = string(content)
	}
	return found
}

func TestSavingSettingsKeepsAFileThatCannotBeRead(t *testing.T) {
	for name, content := range map[string]string{
		"damaged":            `{"mode":"aut`,
		"of a later release": `{` + readableFrom2 + `,"mode":"off"}`,
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			path := filepath.Join(dataDir, update.SettingsName)
			writeFile(t, path, content)
			settings, err := update.LoadSettings(dataDir)
			if err == nil || settings.CallsOut() {
				t.Fatalf("LoadSettings = %+v, %v; want nothing that calls out", settings, err)
			}
			if later := strings.Contains(content, "format"); errors.Is(err, fileformat.ErrNewer) != later ||
				later != strings.Contains(err.Error(), "written by a later version of the updater, nothing was changed") {
				t.Errorf("LoadSettings = %v", err)
			}
			if got, readErr := os.ReadFile(path); readErr != nil || string(got) != content {
				t.Errorf("reading changed it to %s, %v", got, readErr)
			}
			if err = update.SaveSettings(dataDir, update.Settings{Mode: update.ModeCheck}); err != nil {
				t.Fatal(err)
			}
			for aside, kept := range unread(t, dataDir) {
				if kept == content {
					return
				}
				t.Errorf("%s = %s", aside, kept)
			}
			t.Error("the file that could not be read is gone")
		})
	}
}

var unreadable = map[string]func(t *testing.T, path string){
	"empty":              func(t *testing.T, path string) { t.Helper(); writeFile(t, path, "") },
	"names no release":   func(t *testing.T, path string) { t.Helper(); writeFile(t, path, "{}") },
	"of a later release": func(t *testing.T, path string) { t.Helper(); ofFormat2(t, path, readableFrom2) },
}

// Somebody took a release back, and which one cannot be read: no automatic run installs
// anything. An install that somebody asks for ends that, and the record stays.
func TestAHoldThatCannotBeReadHoldsEveryRelease(t *testing.T) {
	for name, spoil := range unreadable {
		t.Run(name, func(t *testing.T) {
			f := updated(t)
			requestRollback(t, f.dataDir)
			if _, err := f.updater.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.updater.Running, f.method.calls = "0.28.0", nil
			f.updater.Source = fakeSource{latest: "v0.30.0"}
			record := filepath.Join(rollbackDir(f), "hold.json")
			spoil(t, record)
			content, err := os.ReadFile(record)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) || !strings.Contains(err.Error(), "hold.json") || f.replacedSomething() {
				t.Fatalf("Run = %v with calls %v, want ErrHeld and the file named", err, f.method.calls)
			}
			if got, readErr := os.ReadFile(record); readErr != nil || string(got) != string(content) {
				t.Errorf("the record is now %s, %v", got, readErr)
			}

			askForInstall(t, f, update.TriggerRequest)
			if _, err = f.updater.Run(t.Context()); err != nil {
				t.Fatalf("an install on request = %v", err)
			}
			if _, err = os.Lstat(record); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the hold is still there: %v", err)
			}
			if left := unread(t, rollbackDir(f)); !slices.Equal(slices.Collect(maps.Values(left)), []string{string(content)}) {
				t.Errorf("set aside: %q, want the record", left)
			}
		})
	}
}

// A place that others can write to says nothing about what was taken back.
func TestAPlaceOthersCanWriteToHoldsEveryRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the access control of the folder is tested with securedir")
	}
	f := updated(t)
	requestRollback(t, f.dataDir)
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.updater.Running, f.method.calls = "0.28.0", nil
	if err := chmod(rollbackDir(f), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) || !strings.Contains(err.Error(), rollbackDir(f)) || f.replacedSomething() {
		t.Fatalf("Run = %v with calls %v, want ErrHeld and the folder named", err, f.method.calls)
	}
	askForInstall(t, f, update.TriggerRequest)
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Errorf("an install on request = %v", err)
	}
}

// The record of an undone update that cannot be read is set aside, also once the update
// that found it has made another rollback point.
func TestTheRecordOfAnUndoneUpdateIsSetAside(t *testing.T) {
	f := undone(t)
	record := filepath.Join(rollbackDir(f), "undone.json")
	ofFormat2(t, record, readableFrom2)
	content, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	f.healthy = func(string) bool { return true }
	if _, err = f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if left := unread(t, rollbackDir(f)); !slices.Equal(slices.Collect(maps.Values(left)), []string{string(content)}) {
		t.Errorf("set aside: %q, want %s", left, content)
	}
}

// What a run cannot finish it leaves as it is, with the reason.
func TestAnAttemptOfALaterFormatIsLeftAlone(t *testing.T) {
	f := courses["update"](t)
	cutWhen(t, f, func() bool { return f.hasStateCopy(t) })
	record := filepath.Join(f.workFolder(t), "attempt.json")
	ofFormat2(t, record, readableFrom2)
	content, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	err = f.again(t)
	if err == nil || !strings.Contains(err.Error(), "written by a later version of the updater, nothing was changed") || f.down() {
		t.Errorf("Run = %v and down = %v, want the reason and the service up", err, f.down())
	}
	if got, readErr := os.ReadFile(record); readErr != nil || string(got) != string(content) {
		t.Errorf("the record is now %s, %v", got, readErr)
	}
}
