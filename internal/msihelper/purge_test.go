// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

func makeDir(t *testing.T, path ...string) string {
	t.Helper()
	dir := filepath.Join(path...)
	if err := securedir.Ensure(dir, securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "file"))
	return dir
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := securedir.WriteFile(path, []byte("x"), securedir.Options{}); err != nil {
		t.Fatal(err)
	}
}

func isThere(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// purgeTest has the data where anyone may make something beside it, as in ProgramData,
// and a folder of somebody else's, which every link leads to.
func purgeTest(t *testing.T) (s setup, f *fakeSystem, out *strings.Builder, elsewhere string) {
	t.Helper()
	s, f, out = setupTest(t)
	name := "widget" + rand.Text()[:8]
	s.Program = name + ".exe"
	elsewhere = makeDir(t, filepath.Dir(s.data), "elsewhere")
	s.data = filepath.Join(openToAll(t, name), name)
	was := purgeTimeout
	purgeTimeout = 300 * time.Millisecond
	t.Cleanup(func() {
		purgeTimeout = was
		if !isThere(filepath.Join(elsewhere, "file")) {
			t.Error("the purge went through a link")
		}
	})
	return s, f, out, elsewhere
}

func TestPurgeUpdaterTakesOnlyWhatTheUpdaterMade(t *testing.T) {
	s, _, _, elsewhere := purgeTest(t)
	beside, name := filepath.Dir(s.data), s.updater()
	var ours, others []string
	for _, end := range []string{"-rollback", "-moving", "-updating", "-update-1", "-taken-0a"} {
		ours = append(ours, makeDir(t, beside, "."+name+end))
	}
	link(t, elsewhere, filepath.Join(ours[0], "x"))
	// Files and links with the updater's names go themselves, and not what a link leads to.
	for _, file := range []string{"." + name + "-taken-0b", ".." + name + "-taken-0b.tmp-1", "." + strings.ToUpper(name) + "-update-2"} {
		ours = append(ours, filepath.Join(beside, file))
		if err := os.WriteFile(filepath.Join(beside, file), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ours = append(ours, filepath.Join(beside, "."+name+"-update-link"))
	link(t, elsewhere, ours[len(ours)-1])
	for _, other := range []string{"." + name, "." + name + "-update", "." + name + "s-rollback", name + "-rollback", "." + name + "-rollback.old",
		"my." + name + "-rollback"} {
		others = append(others, makeDir(t, beside, other))
	}
	open := makeDir(t, beside, "."+name+"-update-open")
	letOthersChange(t, open)
	for range 2 {
		if err := purgeUpdater(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range ours {
		if isThere(path) {
			t.Errorf("%s is still there", path)
		}
	}
	for _, path := range append(others, open, elsewhere) {
		if !isThere(path) {
			t.Errorf("%s is gone", path)
		}
	}
	left := mustFind(t, s).Left["PurgeUpdater"]
	if !strings.HasPrefix(left, open+" was not removed") || strings.Contains(left, "\n") || strings.Contains(left, "rmdir") {
		t.Errorf("left %q", left)
	}
}

func TestPurgeData(t *testing.T) {
	s, f, _, elsewhere := purgeTest(t)
	program := filepath.Join(filepath.Dir(s.own), "Widget", s.Program)
	if err := s.change(func(f *findings) { f.Program = program }); err != nil {
		t.Fatal(err)
	}
	makeDir(t, s.data)
	link(t, elsewhere, filepath.Join(s.data, "link"))
	if err := os.Chmod(filepath.Join(s.data, "file"), 0o400); err != nil { // read-only on Windows
		t.Fatal(err)
	}
	other := []process{{4, program + "x"}, {5, s.data + "x" + string(filepath.Separator) + "tool"}, {6, filepath.Join(elsewhere, s.Program)}}
	f.programs = append([]process{{1, program}, {2, program + ".old1"}, {3, filepath.Join(s.data, "bin", "tool")}}, other...)
	for range 2 {
		if err := purgeData(s); err != nil {
			t.Fatal(err)
		}
	}
	if isThere(s.data) || !slices.Equal(f.programs, other) || len(mustFind(t, s).Left) != 0 {
		t.Errorf("there %t, still running %v, left %v", isThere(s.data), f.programs, mustFind(t, s).Left)
	}
	link(t, elsewhere, s.data)
	if err := purgeData(s); err != nil {
		t.Fatal(err)
	}
	if left := mustFind(t, s).Left["PurgeData"]; !isThere(s.data) || strings.Contains(left, "rmdir") {
		t.Errorf("a link: there %t, left %q", isThere(s.data), left)
	}
}

func TestPurgeDataNamesWhatStayed(t *testing.T) {
	s, _, out, _ := purgeTest(t)
	makeDir(t, s.data)
	db := makeDir(t, s.data, "db")
	for i := range 2 * maxSaid {
		writeFile(t, filepath.Join(db, fmt.Sprint(i)))
	}
	var letGo []func()
	for i := range 2 * maxSaid {
		letGo = append(letGo, hold(t, filepath.Join(db, fmt.Sprint(i))))
	}
	if err := purgeData(s); err != nil {
		t.Fatal(err)
	}
	if left := mustFind(t, s).Left["PurgeData"]; !strings.Contains(left, `rmdir /s /q "`+s.data+`"`) || !strings.Contains(out.String(), "Not removed: "+db) {
		t.Errorf("left %q, says %s", left, out)
	}
	if named := strings.Count(out.String(), "Not removed: "); named != maxSaid || !strings.Contains(out.String(), "and more") {
		t.Errorf("%d files named", named)
	}
	purgeTimeout = 10 * time.Second // it is let go while the purge waits
	go func() {
		time.Sleep(300 * time.Millisecond)
		for _, one := range letGo {
			one()
		}
	}()
	if err := purgeData(s); err != nil || isThere(s.data) || len(mustFind(t, s).Left) != 0 {
		t.Errorf("err %v, there %t, left %v", err, isThere(s.data), mustFind(t, s).Left)
	}
}

func TestStopProgramsLeavesTheUpdateAlone(t *testing.T) {
	s, f, out := setupTest(t)
	f.programs = []process{{1, f.service}, {2, f.service}, {3, f.service + ".old"}, {4, filepath.Join("elsewhere", s.Program)}}
	f.updating = 2
	if err := stopPrograms(s); err != nil || len(f.programs) != 4 || !strings.Contains(out.String(), "No program was ended") {
		t.Errorf("before the program is known: %v, %v, %s", err, f.programs, out)
	}
	if err := errors.Join(find(s), stopPrograms(s)); err != nil {
		t.Fatal(err)
	}
	if want := []process{{2, f.service}, {3, f.service + ".old"}, {4, filepath.Join("elsewhere", s.Program)}}; !slices.Equal(f.programs, want) {
		t.Errorf("still running %v, want %v", f.programs, want)
	}
}

// A command line that runs the program twice starts the second when the first is ended.
func TestStopProgramsLooksAgain(t *testing.T) {
	const always = 1000
	for _, tt := range []struct {
		name     string
		none     bool // no program runs at first
		held     bool
		starters uint32
		late     int
		updating uint32
		unread   int
		broken   string
		left     int
		says     string
		took     time.Duration // at least, and less than a second more; 0 is no wait at all
	}{
		{name: "nothing runs", none: true},
		{name: "only the update runs", held: true, updating: 1, left: 1},
		{name: "one runs", took: quietTime},
		{name: "a second one starts at once", starters: 1, took: quietTime},
		{name: "a second one comes at the third look", starters: 1, late: 3, took: quietTime},
		{name: "one is just starting", none: true, held: true, starters: 1, late: 3, took: quietTime},
		{name: "somebody else has the file", none: true, held: true, took: quietTime, says: "Something else has"},
		{name: "arguments that can be read later", unread: 3, took: quietTime},
		{name: "the update's can be read later", unread: 3, updating: 1, left: 1, took: 3 * lookAgain},
		{name: "arguments that can never be read", unread: always, left: 1, took: startersTimeout, says: "it could be the product's update"},
		{name: "there is always another", starters: always, left: 1, took: startersTimeout, says: "is started again each time"},
		{name: "one cannot be ended", broken: "kill", left: 1, says: "It could not be ended"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, f, out := setupTest(t)
			if err := find(s); err != nil {
				t.Fatal(err)
			}
			out.Reset()
			if !tt.none {
				f.programs = []process{{1, f.service}}
			}
			f.broken, f.updating, f.late, f.held, f.unread = tt.broken, tt.updating, tt.late, tt.held, tt.unread
			for id := range tt.starters {
				f.starters = append(f.starters, process{id + 2, f.service})
			}
			synctest.Test(t, func(t *testing.T) {
				began := time.Now()
				err := stopPrograms(s)
				took := time.Since(began)
				if err != nil || len(f.programs) != tt.left || took < tt.took || took > tt.took+time.Second || tt.took == 0 && took > 0 {
					t.Errorf("err %v, still running %v, took %s", err, f.programs, took)
				}
			})
			if f.refused {
				t.Error("it looked at the file when the next copy could be starting")
			}
			said := out.String()
			for line := range strings.Lines(said) {
				if tt.says == "" && !strings.HasPrefix(line, "Ending ") {
					t.Errorf("says %s", line)
				}
			}
			if !strings.Contains(said, tt.says) {
				t.Errorf("says %s, want %q", said, tt.says)
			}
		})
	}
}

// One that stays is named once, however often another is ended.
func TestStopProgramsNamesOnceWhatStays(t *testing.T) {
	s, f, out := setupTest(t)
	if err := find(s); err != nil {
		t.Fatal(err)
	}
	f.programs, f.stays = []process{{1, f.service}, {2, f.service}}, 1
	synctest.Test(t, func(t *testing.T) {
		if err := stopPrograms(s); err != nil {
			t.Error(err)
		}
	})
	if said := out.String(); strings.Count(said, "(pid 1)") != 1 || strings.Count(said, "(pid 2)") != 1 || len(f.programs) != 1 {
		t.Errorf("still running %v, says %s", f.programs, said)
	}
}

func TestWaitForFiles(t *testing.T) {
	s, f, out, _ := purgeTest(t)
	program := filepath.Join(makeDir(t, filepath.Dir(s.own), "Widget"), s.Program)
	writeFile(t, program)
	f.service = program
	if err := find(s); err != nil {
		t.Fatal(err)
	}
	f.busy = 2
	if err := waitForFiles(s); err != nil || f.busy > 0 || strings.Contains(out.String(), "in use") {
		t.Errorf("%v, asked too little: %d, says %s", err, f.busy, out)
	}
	f.busy = 1000
	if err := waitForFiles(s); err != nil || !strings.Contains(out.String(), s.Program+" is still in use") {
		t.Errorf("%v, says %s", err, out)
	}
}

// The name is the product's, so its folder goes whoever could write to it.
func TestPurgeDataTakesAFolderThatOthersCanChange(t *testing.T) {
	s, _, out, _ := purgeTest(t)
	makeDir(t, s.data)
	letOthersChange(t, s.data)
	if err := purgeData(s); err != nil || isThere(s.data) || len(mustFind(t, s).Left) != 0 {
		t.Errorf("err %v, there %t, left %v", err, isThere(s.data), mustFind(t, s).Left)
	}
	if !strings.Contains(out.String(), "Only programs in the data folder are ended") {
		t.Errorf("says %s", out)
	}
}

func TestPurgeDataStaysAwayFromAParentThatOthersCanChange(t *testing.T) {
	s, _, _, _ := purgeTest(t)
	parent := makeDir(t, filepath.Dir(filepath.Dir(s.own)), "programdata")
	s.data = makeDir(t, parent, "data")
	letOthersChange(t, parent)
	if err := errors.Join(purgeData(s), purgeUpdater(s)); err != nil {
		t.Fatal(err)
	}
	if left := mustFind(t, s).Left["PurgeUpdater"]; !strings.Contains(left, "names begin with ."+s.updater()+"-") {
		t.Errorf("the updater's: left %q", left)
	}
	if left := mustFind(t, s).Left["PurgeData"]; !isThere(s.data) || !strings.HasPrefix(left, s.data+" was not removed") || strings.Contains(left, "rmdir") {
		t.Errorf("there %t, left %q", isThere(s.data), left)
	}
}
