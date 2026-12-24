// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// A package script reads the answer from the status alone, and 1 is any failure.
func TestTheAnswersHaveTheirOwnStatus(t *testing.T) {
	if ExitUnfinished == ExitCannotTell || min(ExitUnfinished, ExitCannotTell) <= 1 {
		t.Errorf("unfinished is %d and cannot tell is %d", ExitUnfinished, ExitCannotTell)
	}
}

// rollbackWith writes a rollback directory with point, if any, and marks.
func rollbackWith(t *testing.T, u *Updater, point string, marks ...string) string {
	t.Helper()
	dir := u.rollbackDir()
	if err := makePrivateDir(dir, u.DataDirTrust); err != nil {
		t.Fatal(err)
	}
	if point != "" {
		put(t, filepath.Join(dir, pointName), point)
	}
	for _, mark := range marks {
		put(t, filepath.Join(dir, mark), "{}\n")
	}
	return dir
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func staging(t *testing.T, u *Updater) string {
	t.Helper()
	dir, err := u.stagingDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

const wholePoint = `{"version":"1.2.0","replacedBy":"1.3.0","at":"2026-12-23T00:00:00Z"}`

// What an update left and cannot be read refuses the removal, and the command in
// the answer is the way out.
func TestCLICannotTell(t *testing.T) {
	cases := map[string]func(*testing.T, *Updater) string{
		"a damaged mark of an update": func(t *testing.T, u *Updater) string {
			dir := staging(t, u)
			put(t, filepath.Join(dir, attemptName), `{"from":"1.2`)
			return dir
		},
		"an empty mark of an update": func(t *testing.T, u *Updater) string {
			dir := staging(t, u)
			put(t, filepath.Join(dir, attemptName), "")
			return dir
		},
		"something else in place of the mark": func(t *testing.T, u *Updater) string {
			dir := staging(t, u)
			if err := os.Mkdir(filepath.Join(dir, attemptName), 0o700); err != nil {
				t.Fatal(err)
			}
			return dir
		},
		"a rollback that had begun from a damaged point": func(t *testing.T, u *Updater) string {
			return rollbackWith(t, u, `{"version":`, askedName)
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			c, u := asked(t)
			dir := damage(t, u)
			before := listing(t, u.place)
			err := c.Run(t.Context(), Args{Unfinished: true})
			if !errors.Is(err, ErrCannotTell) || errors.Is(err, ErrUnfinished) {
				t.Fatalf("Run = %v, want ErrCannotTell", err)
			}
			if after := listing(t, u.place); after != before {
				t.Errorf("it changed the host:\n%s\nis now\n%s", before, after)
			}
			if !strings.Contains(err.Error(), dir) || !strings.HasSuffix(err.Error(), removeCommand(dir)) {
				t.Fatalf("%q does not name %s and the way out", err, dir)
			}
			leftover := listing(t, dir)
			for flag, args := range map[string]Args{"--settle": {Settle: true}, "--scheduled": {Scheduled: true}} {
				if saveErr := u.saveUnsettled("1.2.0", "1.3.0"); saveErr != nil {
					t.Fatal(saveErr)
				}
				got := c.Run(t.Context(), args)
				if !errors.Is(got, ErrCannotTell) || !strings.Contains(got.Error(), dir) {
					t.Errorf("%s = %v, want ErrCannotTell that names %s", flag, got, dir)
				}
				st, _, loadErr := LoadStatus(c.DataDir)
				if loadErr != nil || st.Outcome != OutcomeFailed || st.To != "1.3.0" || !strings.Contains(st.Error, dir) {
					t.Errorf("after %s the last attempt is %+v (%v), want one to 1.3.0 that failed and names %s", flag, st, loadErr, dir)
				}
			}
			if after := listing(t, dir); after != leftover {
				t.Errorf("the leftover changed:\n%s\nis now\n%s", leftover, after)
			}
			typeIt(t, err.Error()[strings.LastIndex(err.Error(), ": ")+2:])
			if err = c.Run(t.Context(), Args{Unfinished: true}); err != nil {
				t.Errorf("after the command it gives: %v", err)
			}
		})
	}
}

// asked is a CLI on a host with data, and an Updater that knows its place.
func asked(t *testing.T) (CLI, *Updater) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "it's here", "data") // the command has to quote it
	writeSettingsFile(t, dataDir, `{"mode":"off"}`)
	c, _, _ := testCLI(t, dataDir)
	release, err := runningIn(t, c) // leaves the lock of an update that ended
	if err != nil {
		t.Fatal(err)
	}
	release()
	u, err := lookAt(c.Product, dataDir, "", c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	return c, u
}

// typeIt runs a command as an administrator types it.
func typeIt(t *testing.T, command string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sh", "-c", strings.TrimPrefix(command, "sudo "))
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(t.Context(), "powershell", "-NoProfile", "-Command", command)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v: %s", command, err, out)
	}
}

// None of these says that an update or a rollback was cut short.
func TestCLIUnfinishedPassesOver(t *testing.T) {
	for name, leave := range map[string]func(*testing.T, *Updater){
		"a download that stopped":     func(t *testing.T, u *Updater) { staging(t, u) },
		"a point nobody asked for":    func(t *testing.T, u *Updater) { rollbackWith(t, u, wholePoint) },
		"a damaged one":               func(t *testing.T, u *Updater) { rollbackWith(t, u, `{"version":`) },
		"what a rollback left behind": func(t *testing.T, u *Updater) { rollbackWith(t, u, "", stateName+begunSuffix) },
		"a similar name": func(t *testing.T, u *Updater) {
			dir := filepath.Join(u.place, "."+u.Product.Name+"-updates")
			if err := makePrivateDir(dir, u.DataDirTrust); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(dir, attemptName), "{")
		},
		"a file with the name of a folder": func(t *testing.T, u *Updater) {
			put(t, filepath.Join(u.place, u.stagingPrefix()+"X"), "{")
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, u := asked(t)
			leave(t, u)
			if err := c.Run(t.Context(), Args{Unfinished: true}); err != nil {
				t.Errorf("Run = %v, want nil", err)
			}
		})
	}
}

func TestTheQuestionIsAnsweredInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stuck := make(chan struct{})
		start := time.Now()
		err := inTime(t.Context(), func() error { <-stuck; return nil })
		if !errors.Is(err, ErrCannotTell) || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 30*time.Second {
			t.Errorf("after %v: %v, want ErrCannotTell after 30s", time.Since(start), err)
		}
		close(stuck)
	})
}

// commandIn is the path that the command in an answer deletes, or empty.
func commandIn(answer string) string {
	start, quoted := "sudo rm -rf '", `'\''`
	if runtime.GOOS == "windows" {
		start, quoted = "Remove-Item -Recurse -Force -LiteralPath '", "''"
	}
	_, path, found := strings.Cut(answer, start)
	if !found {
		return ""
	}
	return strings.ReplaceAll(strings.TrimSuffix(path, "'"), quoted, "'")
}

// Whatever is found, a command in the answer deletes a folder the updater made, and
// never one it works in. An empty want is an answer without a command.
func TestNoAnswerDeletesMoreThanTheUpdaterMade(t *testing.T) {
	const wholeAttempt = `{"from":"1.2.0","to":"1.3.0"}`
	named := func(t *testing.T, u *Updater, suffix, mark string) {
		t.Helper()
		dir := filepath.Join(u.place, u.stagingPrefix()+suffix)
		if err := makePrivateDir(dir, u.DataDirTrust); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(dir, attemptName), mark)
	}
	for name, tc := range map[string]struct {
		leave   func(*testing.T, *Updater) (want string)
		is      error
		mention string
	}{
		"an update that was cut off": {func(t *testing.T, u *Updater) string {
			dir := staging(t, u)
			put(t, filepath.Join(dir, attemptName), wholeAttempt)
			return dir
		}, ErrUnfinished, "To finish it"},
		"one with the name an older release gave": {func(t *testing.T, u *Updater) string {
			named(t, u, "4294967295", wholeAttempt)
			return filepath.Join(u.place, u.stagingPrefix()+"4294967295")
		}, ErrUnfinished, "To finish it"},
		"a damaged one": {func(t *testing.T, u *Updater) string {
			dir := staging(t, u)
			put(t, filepath.Join(dir, attemptName), "{")
			return dir
		}, ErrCannotTell, "only whole copy"},
		"a rollback that had begun from a damaged point": {func(t *testing.T, u *Updater) string {
			return rollbackWith(t, u, "{", askedName)
		}, ErrCannotTell, "only whole copy"},
		"something else where the running one is told": {func(t *testing.T, u *Updater) string {
			if err := os.RemoveAll(u.runningDir()); err != nil {
				t.Fatal(err)
			}
			put(t, u.runningDir(), "")
			return u.runningDir()
		}, ErrCannotTell, "If you know that none is"},
		"a whole mark under another name": {func(t *testing.T, u *Updater) string {
			named(t, u, "of-last-week", wholeAttempt)
			return ""
		}, ErrUnfinished, "move it elsewhere"},
		"a damaged mark under another name": {func(t *testing.T, u *Updater) string {
			named(t, u, "of-last-week", "{")
			return ""
		}, ErrCannotTell, "move it elsewhere"},
		"a place that cannot be read": {func(t *testing.T, u *Updater) string {
			u.place = filepath.Join(u.DataDir, SettingsName) // a file, on every system
			return ""
		}, ErrCannotTell, "have its disk checked"},
		"a place that is gone": {func(_ *testing.T, u *Updater) string {
			u.place = filepath.Join(u.place, "gone")
			return ""
		}, ErrCannotTell, "have its disk checked"},
	} {
		t.Run(name, func(t *testing.T) {
			_, u := asked(t)
			want := tc.leave(t, u)
			err := u.whatIsUnfinished()
			if !errors.Is(err, tc.is) || !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("it answers %v, want %v that says %q", err, tc.is, tc.mention)
			}
			got := commandIn(err.Error())
			if got != want {
				t.Errorf("the command deletes %q, want %q", got, want)
			}
			if got != "" && (u.worksIn(got) || !u.madeByUpdater(got)) {
				t.Errorf("the command deletes %q, which the updater did not make", got)
			}
		})
	}
}

// A directory may become unreadable while the question is being answered.
func TestDamagedNamesNoSharedDirectory(t *testing.T) {
	_, u := asked(t)
	u.place += "\x00" // no system can read that, and none says it does not exist
	if path, err := u.damaged(); err == nil || path != "" {
		t.Errorf("damaged = %q, %v; want an error and no path", path, err)
	}
}

func TestAPlaceWithoutPermission(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the mode does not keep this account out")
	}
	_, u := asked(t)
	before, err := os.Stat(u.place)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(u.place, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(u.place, before.Mode()) })
	err = u.whatIsUnfinished()
	if !errors.Is(err, ErrCannotTell) || commandIn(err.Error()) != "" || !strings.Contains(err.Error(), u.place) {
		t.Errorf("it answers %v, want ErrCannotTell that names %s and no command", err, u.place)
	}
}

func TestSuggestRefusesWhatTheUpdaterWorksIn(t *testing.T) {
	_, u := asked(t)
	link := filepath.Join(u.place, u.rollbackName())
	if err := os.Symlink(u.place, link); err != nil {
		t.Logf("no link here: %v", err)
		link = u.place
	}
	for _, path := range []string{
		u.place, u.place + string(filepath.Separator), filepath.Join(u.DataDir, ".."), link,
		u.DataDir, filepath.Dir(u.place), filepath.VolumeName(u.place) + string(filepath.Separator),
	} {
		if got := u.suggest("delete it", path); got != "" {
			t.Errorf("for %s it suggests %q", path, got)
		}
	}
	for _, path := range []string{
		filepath.Join(u.DataDir, u.rollbackName()), filepath.Join(u.place, "other"),
		filepath.Join(u.place, u.stagingPrefix()), filepath.Join(u.place, u.stagingPrefix()+"*"), u.rollbackName(), "",
	} {
		if got := u.suggest("delete it", path); commandIn(got) != "" {
			t.Errorf("for %q it suggests %q", path, got)
		}
	}
}
