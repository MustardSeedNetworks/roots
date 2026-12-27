// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

const folderRecord = "data-folder.json"

// anotherFolder is what the data folder's link leads to after the cut: beside the
// first one, so that the unfinished update is found, and with data of its own.
func (f *fixture) anotherFolder(t *testing.T) string {
	t.Helper()
	other := filepath.Join(filepath.Dir(f.dataDir), "other")
	if err := os.Mkdir(other, 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(other, "installed"), "v0.29.0")
	writeFile(t, filepath.Join(other, "widget.db"), "other results")
	return other
}

// behind is an update of a data folder that a link leads to.
func behind(f *fixture) *fixture {
	update.SetLink(f.updater, filepath.Join(filepath.Dir(f.dataDir), "link"))
	return f
}

func (f *fixture) onFolder(dir string) {
	f.updater.DataDir, f.dataDir, f.method.dataDir = dir, dir, dir
}

// The data folder's link can lead elsewhere since an update was cut off. Its undoing
// would replace the data of the other folder.
func TestACutUpdateIsNotSettledOnAnotherFolder(t *testing.T) {
	f := behind(beforeUpdate(t))
	own := f.dataDir
	cutWithoutService(t, f)
	other := f.anotherFolder(t)
	before := names(t, filepath.Dir(own)) + names(t, f.attemptDir(t))

	f.onFolder(other)
	if !f.unfinished() {
		t.Error("the update does not count as unfinished")
	}
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), own) || !strings.Contains(err.Error(), other) ||
		!strings.Contains(err.Error(), "Nothing was changed") {
		t.Errorf("Run = %v; want both folders named", err)
	}
	if len(f.method.calls) != 0 || names(t, other) != "installed widget.db " || f.read(t, "widget.db") != "other results" {
		t.Errorf("calls %v, the other folder holds %s", f.method.calls, names(t, other))
	}
	if after := names(t, filepath.Dir(own)) + names(t, f.attemptDir(t)); after != before {
		t.Errorf("there is\n%s\nafter\n%s", after, before)
	}

	f.onFolder(own)
	settle(t, f)
	if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v0.28.0 results" {
		t.Errorf("back on its own folder there is %q", got)
	}
}

func TestACutUpdateWithADamagedFolderRecord(t *testing.T) {
	for name, damage := range map[string]func(path string) error{
		"empty":         func(path string) error { return os.WriteFile(path, nil, 0o600) },
		"half":          func(path string) error { return os.WriteFile(path, []byte(`{"pa`), 0o600) },
		"no folder":     func(path string) error { return os.WriteFile(path, []byte(`{}`), 0o600) },
		"not absolute":  func(path string) error { return os.WriteFile(path, []byte(`{"path":"widget"}`), 0o600) },
		"not a file":    func(path string) error { return errors.Join(os.Remove(path), os.Mkdir(path, 0o700)) },
		"a later field": func(path string) error { return os.WriteFile(path, []byte(`{"path":"/a","more":1}`), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			f := behind(beforeUpdate(t))
			cutWithoutService(t, f)
			path := filepath.Join(f.attemptDir(t), folderRecord)
			if err := damage(path); err != nil {
				t.Fatal(err)
			}
			before := names(t, filepath.Dir(f.dataDir)) + names(t, f.attemptDir(t)) + names(t, f.dataDir)
			_, err := f.updater.Run(t.Context())
			if err == nil || !strings.Contains(err.Error(), folderRecord) {
				t.Errorf("Run = %v; want %s named", err, folderRecord)
			}
			after := names(t, filepath.Dir(f.dataDir)) + names(t, f.attemptDir(t)) + names(t, f.dataDir)
			if len(f.method.calls) != 0 || after != before || !f.unfinished() {
				t.Errorf("calls %v, unfinished = %v, there is\n%s\nafter\n%s", f.method.calls, f.unfinished(), after, before)
			}
		})
	}
}

// Without a link there is no record, and nothing that can be damaged. If a link is there
// when the update is to be finished, somebody has put it there since.
func TestALinkThatIsNewSinceTheCut(t *testing.T) {
	f := beforeUpdate(t)
	cutWithoutService(t, f)
	if _, err := os.Lstat(filepath.Join(f.attemptDir(t), folderRecord)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("without a link there is a record: %v", err)
	}
	behind(f)
	_, err := f.updater.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "link was no link") || len(f.method.calls) != 0 {
		t.Errorf("Run = %v, calls %v; want it to stop", err, f.method.calls)
	}
	update.SetLink(f.updater, "")
	settle(t, f)
	wantUndone(t, f, "0.28.0", "")
}

// A rollback point is of one folder too. Another one is not rolled back with it, and
// is not kept from an update by it.
func TestTheRollbackPointOfAnotherFolder(t *testing.T) {
	f := behind(beforeUpdate(t))
	own := f.dataDir
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.updater.Running = "0.29.0"
	other := f.anotherFolder(t)
	f.onFolder(other)
	requestRollback(t, other)
	f.method.calls = nil
	_, err := f.updater.Run(t.Context())
	if !errors.Is(err, update.ErrRollbackRefused) || !strings.Contains(err.Error(), own) {
		t.Errorf("Run = %v; want the rollback refused for %s", err, own)
	}
	if len(f.method.calls) != 0 || f.read(t, "widget.db") != "other results" || f.unfinished() {
		t.Errorf("calls %v, unfinished = %v, widget.db = %q", f.method.calls, f.unfinished(), f.read(t, "widget.db"))
	}

	f.onFolder(own)
	requestRollback(t, own)
	if got, runErr := f.updater.Run(t.Context()); runErr != nil || got != "0.28.0" {
		t.Errorf("on its own folder Run = %q, %v", got, runErr)
	}
}

// The record is there from before the update counts as begun until it is over.
func TestTheFolderIsOnRecordBeforeTheUpdateBegins(t *testing.T) {
	f := behind(beforeUpdate(t))
	begun := 0
	update.SetAfterStep(f.updater, func() {
		marks, err := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "attempt.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, mark := range marks {
			begun++
			if text, readErr := os.ReadFile(filepath.Join(filepath.Dir(mark), folderRecord)); readErr != nil ||
				!strings.Contains(string(text), "widget") {
				t.Errorf("the attempt is marked and the folder is %q, %v", text, readErr)
			}
		}
	})
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if begun == 0 {
		t.Error("no step was seen with the attempt marked")
	}
	if _, err := os.Stat(filepath.Join(rollbackDir(f), folderRecord)); err != nil {
		t.Errorf("the rollback point: %v", err)
	}
}

// cutUnderWay cuts the update off once the data says that it is under way.
func (f *fixture) cutUnderWay(t *testing.T) {
	t.Helper()
	cutBefore(t, f, func(f *fixture) bool {
		st, _, err := update.LoadStatus(f.dataDir)
		return err == nil && st.Outcome == update.OutcomeUnsettled
	})
	f.healthy = func(string) bool { return slices.Contains(f.method.calls, "reapply v0.28.0") }
	f.method.calls = nil
}

// moved is f with its data in a folder elsewhere, and a link in the place where it was.
func (f *fixture) moved(t *testing.T) (was string) {
	t.Helper()
	was = f.dataDir
	folder := filepath.Join(t.TempDir(), "widget")
	if err := os.Rename(was, folder); err != nil {
		t.Fatal(err)
	}
	f.onFolder(folder)
	update.SetLink(f.updater, was)
	return was
}

// Somebody moves the data to another disk and puts a link in its place while an update or
// a rollback is unfinished. Its folder stays where the data was.
func TestTheDataFolderIsMovedBehindALinkAfterTheCut(t *testing.T) {
	for name, cut := range map[string]func(t *testing.T) *fixture{
		"update": func(t *testing.T) *fixture {
			t.Helper()
			f := beforeUpdate(t)
			f.cutUnderWay(t)
			return f
		},
		"rollback": func(t *testing.T) *fixture {
			t.Helper()
			f := updated(t)
			requestRollback(t, f.dataDir)
			if !cutAt(t, f.updater, func() {
				if f.unfinished() {
					panic(powerCut{})
				}
			}) {
				t.Fatal("the rollback was not cut off")
			}
			f.method.calls = nil
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := cut(t)
			was := f.moved(t)
			before := names(t, filepath.Dir(was)) + names(t, f.dataDir) + names(t, filepath.Dir(f.dataDir))
			_, err := f.updater.Run(t.Context())
			if err == nil || !strings.Contains(err.Error(), was+" was no link") ||
				!strings.Contains(err.Error(), filepath.Join(filepath.Dir(was), ".widget-")) {
				t.Errorf("Run = %v; want the link and the update's folder named", err)
			}
			after := names(t, filepath.Dir(was)) + names(t, f.dataDir) + names(t, filepath.Dir(f.dataDir))
			if len(f.method.calls) != 0 || after != before {
				t.Errorf("calls %v, there is\n%s\nafter\n%s", f.method.calls, after, before)
			}

			if err = os.Rename(f.dataDir, was); err != nil {
				t.Fatal(err)
			}
			f.onFolder(was)
			update.SetLink(f.updater, "")
			if !f.unfinished() {
				t.Error("with the folder back it does not count as unfinished")
			}
			_, _ = f.updater.Run(t.Context())
			if f.unfinished() || f.read(t, "installed") != "v0.28.0" {
				t.Errorf("with the folder back, unfinished = %v and %s is installed", f.unfinished(), f.read(t, "installed"))
			}
		})
	}
}

// What else lies in the link's place does not bar an update.
func TestWhatIsNotThisUpdateBesideTheLink(t *testing.T) {
	underWay := func(t *testing.T, f *fixture) {
		t.Helper()
		if err := update.SaveStatus(f.dataDir, update.Status{
			At: time.Now(), Outcome: update.OutcomeUnsettled, From: "0.28.0", To: "0.29.0",
		}); err != nil {
			t.Fatal(err)
		}
	}
	for name, arrange := range map[string]func(t *testing.T) *fixture{
		"another installation's update": func(t *testing.T) *fixture {
			t.Helper()
			other := beforeUpdate(t)
			other.cutUnderWay(t)
			f := beforeUpdate(t)
			f.moved(t)
			update.SetLink(f.updater, filepath.Join(filepath.Dir(other.dataDir), "link"))
			return f
		},
		"another product's update": func(t *testing.T) *fixture {
			t.Helper()
			f := beforeUpdate(t)
			f.cutUnderWay(t)
			dir := f.attemptDir(t)
			if err := os.Rename(dir, strings.Replace(dir, ".widget-", ".gadget-", 1)); err != nil {
				t.Fatal(err)
			}
			f.moved(t)
			underWay(t, f)
			return f
		},
		"a finished way back": func(t *testing.T) *fixture {
			t.Helper()
			f := updated(t)
			f.updater.Running = "0.28.0"
			f.moved(t)
			underWay(t, f)
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := arrange(t)
			f.healthy = func(string) bool { return true }
			f.method.calls = nil
			if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
				t.Errorf("Run = %q, %v", got, err)
			}
		})
	}
}

// An update that was cut off before anything was installed stays behind when the folder is
// moved. The next one begins anew, and is finished itself when it is cut off.
func TestAnAttemptLeftBesideTheLinkDoesNotBarTheNext(t *testing.T) {
	f := beforeUpdate(t)
	cutWithoutService(t, f) // the data does not say yet that an update is under way
	f.moved(t)
	f.cutUnderWay(t)
	settle(t, f)
	if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v0.28.0 results" {
		t.Errorf("there is %q", got)
	}
}

// The folder is moved back later, with what the service has saved since. The attempt that
// was left there is found again then, and its copy of the data is the older one.
func TestAnAttemptLeftBesideTheLinkKeepsTheNewerData(t *testing.T) {
	for _, between := range []bool{false, true} {
		for name, comesUp := range map[string]func(calls []string) bool{
			"is up":             func([]string) bool { return true },
			"comes up":          func(calls []string) bool { return slices.Contains(calls, "start") },
			"is up once put on": func(calls []string) bool { return strings.Contains(strings.Join(calls, " "), "apply") },
		} {
			t.Run(fmt.Sprintf("update in between %v, the service %s", between, name), func(t *testing.T) {
				f := beforeUpdate(t)
				cutWithoutService(t, f)
				was := f.moved(t)
				release := "0.28.0"
				if between {
					f.healthy = func(string) bool { return true }
					if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
						t.Fatalf("the update in the new place: %q, %v", got, err)
					}
					release = "0.29.0"
				}
				writeFile(t, filepath.Join(f.dataDir, "widget.db"), "saved since")
				if err := os.Rename(f.dataDir, was); err != nil {
					t.Fatal(err)
				}
				f.onFolder(was)
				update.SetLink(f.updater, "")
				f.updater.Running = release
				f.method.calls = nil
				f.healthy = func(string) bool { return comesUp(f.method.calls) }
				_, err := f.updater.Run(t.Context())
				t.Logf("Run = %v, calls %v", err, f.method.calls)
				if got := f.read(t, "installed") + " " + f.read(t, "widget.db"); got != "v"+release+" saved since" || f.unfinished() {
					t.Errorf("there is %q, unfinished = %v", got, f.unfinished())
				}
			})
		}
	}
}

// A way back that was kept before there was a link is of the folder that was there. The
// next update keeps a new one.
func TestARollbackPointFromBeforeTheLink(t *testing.T) {
	f := updated(t)
	behind(f)
	requestRollback(t, f.dataDir)
	_, err := f.updater.Run(t.Context())
	if !errors.Is(err, update.ErrRollbackRefused) || !strings.Contains(err.Error(), "The next update replaces it") ||
		len(f.method.calls) != 0 {
		t.Errorf("Run = %v, calls %v; want the rollback refused", err, f.method.calls)
	}
}
