// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/flush"
)

// A copy of this test binary with a version at its end is a program that says so.
const versionTail = "\nwidget-version:"

// windowsInstaller is what askInstaller is outside tests.
var windowsInstaller func() (bool, error)

func TestMain(m *testing.M) {
	exe, err := os.Executable()
	if err == nil && strings.Contains(filepath.Base(exe), "widget.exe") {
		os.Exit(widget(exe, os.Args[1:]))
	}
	// The installed program is this one where a test names none. Any other program would answer,
	// and this one would run all tests, each of which could ask again.
	if strings.Join(os.Args[1:], " ") == "version --json" {
		fmt.Fprintln(os.Stderr, "this is a test, which has no version")
		os.Exit(1)
	}
	// Tests of other packages install and upgrade at the same time.
	windowsInstaller = askInstaller
	askInstaller, leftUpgrade = nil, nil
	sinceBoot = func() time.Duration { return afterBoot }
	// Thousands of small writes, and what they are for shows only after a power cut:
	// scripts/test-update-kill.sh. The tests on small disks need them. The room is held
	// thousands of times as well, over 130 MB each: a test that needs it calls [TakeRealRoom].
	if os.Getenv("UPDATE_TEST_FLUSH") == "" {
		flush.Skip()
		takeRoom = noteRoomWithoutTakingIt
	}
	os.Exit(m.Run())
}

// noteRoomWithoutTakingIt is reserve with an empty file in place of the room.
func noteRoomWithoutTakingIt(folder *os.Root, name string, size uint64) (uint64, error) {
	file, err := folder.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	return size, file.Close()
}

func widget(exe string, args []string) int {
	if strings.Join(args, " ") != "version --json" {
		dir, err := os.OpenRoot(filepath.Dir(exe))
		if err != nil {
			return 1
		}
		defer dir.Close()
		if dir.WriteFile(filepath.Base(exe)+".ran", []byte(strings.Join(args, " ")), 0o600) != nil || strings.Join(args, " ") == "update --scheduled" {
			return 1 // this product's scheduled run always fails
		}
		return 0
	}
	body, err := os.ReadFile(exe)
	if err != nil {
		return 1
	}
	fmt.Printf("{\"version\":%q}\n", body[bytes.LastIndex(body, []byte(versionTail))+len(versionTail):])
	return 0
}

func program(t *testing.T, version string) []byte {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	return append(body, versionTail+version...)
}

// cutProgram is a host where an update to 1.3.0 was cut off after 1.2.0 was moved
// aside. The installed name holds installed, or nothing if that is nil.
func cutProgram(t *testing.T, installed []byte) (c CLI, exe string, logged *bytes.Buffer) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"off"}`)
	c, _, logged = testCLI(t, dataDir)
	u, err := lookAt(c.Product, dataDir, "", c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(staging(t, u), attemptName), `{"from":"1.2.0","to":"1.3.0"}`)
	exe = filepath.Join(t.TempDir(), "widget.exe")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	write := func(path string, body []byte) {
		if err := copyProgram(self, path); err != nil { // for its mode
			t.Fatal(err)
		}
		put(t, path, string(body))
	}
	write(exe+".old", program(t, "1.2.0"))
	write(exe+".old1", program(t, "1.3.0"))
	if installed != nil {
		write(exe, installed)
	}
	if err = writeProgramRecord(exe, programRecord{Version: "1.2.0"}); err != nil {
		t.Fatal(err)
	}
	return c, exe, logged
}

func TestPutBack(t *testing.T) {
	whole := program(t, "1.3.0")
	for name, tt := range map[string]struct {
		installed []byte
		want      string
	}{
		"no program":         {nil, "1.2.0"},
		"an empty one":       {[]byte{}, "1.2.0"},
		"one that is cut":    {whole[:len(whole)/3], "1.2.0"},
		"one without a name": {program(t, ""), "1.2.0"},
		"one that runs":      {whole, "1.3.0"},
	} {
		t.Run(name, func(t *testing.T) {
			c, exe, logged := cutProgram(t, tt.installed)
			if err := c.putBack(t.Context(), exe, Args{Settle: true}); err != nil {
				t.Fatalf("putBack = %v", err)
			}
			if got, err := reportedVersion(t.Context(), exe); got != tt.want || err != nil {
				t.Errorf("installed is %s (%v), want %s", got, err, tt.want)
			}
			if ran, err := os.ReadFile(exe + ".ran"); string(ran) != "update --settle" || err != nil {
				t.Errorf("it ran with %q (%v)", ran, err)
			}
			if told := strings.Contains(logged.String(), "update.program_restored"); told != (tt.want == "1.2.0") {
				t.Errorf("logged:\n%s", logged)
			}
			if !exists(exe + ".old") {
				t.Error("the recorded program is gone; another cut would find none")
			}
		})
	}
}

func TestTheInstalledProgramSaysWhetherTheReleaseWasOn(t *testing.T) {
	a := attempt{From: "1.2.0", To: "1.3.0"}
	for name, tt := range map[string]struct {
		installed []byte
		running   string
		want      bool
	}{
		"the one from before":            {program(t, "v1.2.0"), "v1.2.0", true},
		"the new one":                    {program(t, "1.3.0"), "1.2.0", false},
		"one that does not run":          {[]byte{}, "1.2.0", false},
		"none":                           {nil, "1.2.0", false},
		"another than this run, the new": {program(t, "1.2.0"), "v1.3.0", false},
	} {
		t.Run(name, func(t *testing.T) {
			c, exe, _ := cutProgram(t, tt.installed)
			u := &Updater{Method: windowsMethod{exe: exe}, DataDir: c.DataDir, Running: tt.running}
			if got := u.neverOn(t.Context(), c.Log, t.TempDir(), a); got != tt.want {
				t.Errorf("neverOn = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPutBackPassesTheOutcomeOn(t *testing.T) {
	c, exe, _ := cutProgram(t, nil)
	if err := c.putBack(t.Context(), exe, Args{Scheduled: true}); err == nil || !exists(exe+".ran") {
		t.Errorf("the scheduled run failed, and putBack = %v", err)
	}
}

func TestPutBackTakesOnlyWhatATaskAsks(t *testing.T) {
	c, exe, _ := cutProgram(t, nil)
	for _, args := range []Args{{}, {Unfinished: true}, {ModeSet: true, Mode: ModeOff}} {
		if err := c.putBack(t.Context(), exe, args); err == nil || !strings.Contains(err.Error(), exe) || exists(exe) {
			t.Errorf("putBack(%+v) = %v, program there: %v", args, err, exists(exe))
		}
	}
}

func TestPutBackLeavesTheProgramAlone(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(t *testing.T, c CLI, exe string)
		says   string
	}{
		"no unfinished update": {func(t *testing.T, c CLI, _ string) {
			attempts, err := filepath.Glob(filepath.Join(filepath.Dir(c.DataDir), ".widget-update-*"))
			if err != nil || len(attempts) != 1 || os.RemoveAll(attempts[0]) != nil {
				t.Fatal(attempts, err)
			}
		}, "no unfinished update"},
		"no record": {func(t *testing.T, _ CLI, exe string) {
			if err := forgetProgram(exe); err != nil {
				t.Fatal(err)
			}
		}, "no record"},
		"a record that cannot be read": {func(t *testing.T, _ CLI, exe string) {
			put(t, programRecordPath(exe), "{")
		}, "widget.exe.old.json"},
		"a record without a version": {func(t *testing.T, _ CLI, exe string) {
			put(t, programRecordPath(exe), "{}")
		}, "names no version"},
		"another version": {func(t *testing.T, _ CLI, exe string) {
			if err := os.Rename(exe+".old1", exe+".old"); err != nil {
				t.Fatal(err)
			}
		}, "is 1.3.0, and the unfinished update needs 1.2.0"},
		"the recorded one is broken": {func(t *testing.T, _ CLI, exe string) {
			put(t, exe+".old", "")
		}, "does not run"},
	} {
		t.Run(name, func(t *testing.T) {
			c, exe, logged := cutProgram(t, nil)
			tt.change(t, c, exe)
			err := c.putBack(t.Context(), exe, Args{Settle: true})
			if err == nil || !strings.Contains(err.Error(), tt.says) || !strings.Contains(err.Error(), "install the newest package") {
				t.Errorf("putBack = %v, want an error with %q and what to do", err, tt.says)
			}
			if exists(exe) || exists(exe+".new") || exists(exe+".ran") {
				t.Error("it changed the program")
			}
			if !strings.Contains(logged.String(), "update.program_missing") {
				t.Errorf("logged:\n%s", logged)
			}
		})
	}
}

func TestPutBackLeavesAProgramThatHadNoTimeToAnswer(t *testing.T) {
	slow, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	ended, end := context.WithCancel(t.Context())
	end()
	for name, ctx := range map[string]context.Context{"slow": slow, "the run was ended": ended} {
		t.Run(name, func(t *testing.T) {
			c, exe, _ := cutProgram(t, program(t, "1.3.0"))
			if err := c.ensureProgram(ctx, exe); err != nil {
				t.Errorf("ensureProgram = %v", err)
			}
			if got, err := reportedVersion(t.Context(), exe); got != "1.3.0" || err != nil {
				t.Errorf("installed is %s (%v), want 1.3.0", got, err)
			}
		})
	}
}

// A scheduled run with nothing to finish would begin an update while this program runs
// under the name that it needs.
func TestPutBackHandsOverOnlyAnUnfinishedUpdate(t *testing.T) {
	c, exe, _ := cutProgram(t, program(t, "1.3.0"))
	attempts, err := filepath.Glob(filepath.Join(filepath.Dir(c.DataDir), ".widget-update-*"))
	if err != nil || len(attempts) != 1 || os.RemoveAll(attempts[0]) != nil {
		t.Fatal(attempts, err)
	}
	if err = c.putBack(t.Context(), exe, Args{Scheduled: true}); err != nil || exists(exe+".ran") {
		t.Errorf("putBack = %v, handed over: %v", err, exists(exe+".ran"))
	}
	if exists(programRecordPath(exe)) {
		t.Error("the record is still there, so the tasks would start this program again")
	}
}

// The program is missing for good reason while an update is under way.
func TestPutBackDuringAnUpdate(t *testing.T) {
	c, exe, _ := cutProgram(t, nil)
	u, err := lookAt(c.Product, c.DataDir, "", c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	ended, err := u.holdRunning()
	if err != nil {
		t.Fatal(err)
	}
	defer ended()
	if err = c.putBack(t.Context(), exe, Args{Scheduled: true}); err != nil || exists(exe) || exists(exe+".ran") {
		t.Errorf("putBack = %v, program there: %v", err, exists(exe))
	}
}

func TestTidyProgramsKeepsWhatAnUpdateNeeds(t *testing.T) {
	c, exe, _ := cutProgram(t, nil)
	c.tidyPrograms(exe)
	if !exists(exe+".old") || exists(exe+".old1") || !exists(programRecordPath(exe)) {
		t.Error("while an update is unfinished only the recorded program stays")
	}
	u, err := lookAt(c.Product, c.DataDir, "", c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	work, _, found := u.cutShortUpdate()
	if !found {
		t.Fatal("no attempt")
	}
	if err = os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	c.tidyPrograms(exe)
	if left, err := filepath.Glob(exe + ".old*"); err != nil || len(left) != 0 {
		t.Errorf("left once it is over: %v (%v)", left, err)
	}
}

func TestTidyProgramsKeepsTheRecordIfItCannotTell(t *testing.T) {
	c, exe, _ := cutProgram(t, nil)
	c.DataDir = filepath.Join(exe+".old", "data") // below a file
	if runtime.GOOS != "windows" {
		if os.Geteuid() == 0 {
			t.Skip("root can always write the system's directory")
		}
		c.DataDir = "/usr/widget/data" // without a safe place
	}
	c.tidyPrograms(exe)
	if !exists(exe+".old") || !exists(programRecordPath(exe)) {
		t.Error("the record or its program is gone")
	}
}

func TestMovedFrom(t *testing.T) {
	for exe, want := range map[string]string{
		"/p/widget.exe.old": "/p/widget.exe", "/p/widget.exe.old7": "/p/widget.exe",
		"/p/widget.exe": "", "/p/widget.exe.old8": "", "/p/x.older/widget.exe": "", "/p/widget.exe.old.json": "",
	} {
		if got, aside := movedFrom(exe); got != want || aside != (want != "") {
			t.Errorf("movedFrom(%s) = %q, %v", exe, got, aside)
		}
	}
}
