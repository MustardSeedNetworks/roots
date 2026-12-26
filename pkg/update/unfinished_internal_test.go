// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"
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
	dir, err := u.stagingDir(attempt{From: "1.2.0", To: "1.3.0"})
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
			offered := rollbackOffer(t, c.DataDir)
			release, err2 := u.holdRunning()
			if err2 != nil {
				t.Fatal(err2)
			}
			synctest.Test(t, func(t *testing.T) { // each run waits for the lock of the other one
				for flag, args := range map[string]Args{"--settle": {Settle: true}, "--scheduled": {Scheduled: true}} {
					if saveErr := u.saveUnsettled("1.2.0", "1.3.0"); saveErr != nil {
						t.Fatal(saveErr)
					}
					got := c.Run(t.Context(), args)
					if st, _, loadErr := LoadStatus(c.DataDir); got != nil || loadErr != nil || st.Outcome != OutcomeUnsettled {
						t.Errorf("%s while an update runs = %v, status %+v (%v); want nothing changed", flag, got, st, loadErr)
					}
				}
			})
			if !exists(offered) {
				t.Error("going back is not offered any more while an update runs")
			}
			release()
			for flag, args := range map[string]Args{"--settle": {Settle: true}, "--scheduled": {Scheduled: true}} {
				if saveErr := u.saveUnsettled("1.2.0", "1.3.0"); saveErr != nil {
					t.Fatal(saveErr)
				}
				got := c.Run(t.Context(), args)
				if got == nil || errors.Is(got, ErrCannotTell) || !strings.HasSuffix(got.Error(), removeCommand(dir)) {
					t.Errorf("%s = %v, want the command that deletes %s, and no answer to --unfinished", flag, got, dir)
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
			if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Errorf("--scheduled after the command = %v", err)
			}
			if st, found, loadErr := LoadStatus(c.DataDir); found || loadErr != nil {
				t.Errorf("after the command the status still is %+v (%v)", st, loadErr)
			}
		})
	}
}

// A leftover on a host where no update was tried yet is noted, and then nothing about
// it stays once it is gone.
func TestLeftoverWithoutAnAttempt(t *testing.T) {
	c, u := asked(t)
	dir := staging(t, u)
	put(t, filepath.Join(dir, attemptName), "{")
	around := func() string { // all but the data, where the status is
		return strings.Join(slices.DeleteFunc(strings.Split(listing(t, u.place), "\n"), func(line string) bool {
			return strings.Contains(line, filepath.Join("it's here", "data"))
		}), "\n")
	}
	before := around()
	if err := c.Run(t.Context(), Args{Scheduled: true}); err == nil {
		t.Error("--scheduled = nil with a leftover")
	}
	if after := around(); after != before {
		t.Errorf("it left something behind:\n%s\nis now\n%s", before, after)
	}
	if running, err := u.updateRunning(); running || err != nil {
		t.Errorf("afterwards an update runs = %v (%v), want the lock free", running, err)
	}
	if st, _, err := LoadStatus(c.DataDir); err != nil || st.Outcome != OutcomeFailed || !strings.HasSuffix(st.Error, removeCommand(dir)) {
		t.Errorf("status = %+v (%v), want a failure that says how to delete %s", st, err, dir)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Errorf("--scheduled once it is gone = %v", err)
	}
	if st, found, err := LoadStatus(c.DataDir); found || err != nil {
		t.Errorf("once it is gone the status is %+v (%v), want none", st, err)
	}
}

func TestStatusWithLeftover(t *testing.T) {
	note := func(cause string) error { return errors.New(leftoverNote + "\n" + cause) }
	at := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	own := "could not see: " + ErrCannotTell.Error() + ": the disk is gone"
	for name, tt := range map[string]struct {
		st     Status
		reason error
		want   Status
	}{
		"a failure of its own keeps its text": {
			Status{At: at, Outcome: OutcomeFailed, Error: own}, note("b"),
			Status{At: at, Outcome: OutcomeFailed, Error: own + "\n" + note("b").Error()},
		},
		"and has it again": {
			Status{At: at, Outcome: OutcomeFailed, Error: own + "\n" + note("b").Error()}, nil,
			Status{At: at, Outcome: OutcomeFailed, Error: own},
		},
		"a new reason replaces the old one": {
			Status{At: at, Outcome: OutcomeInstalled, Error: note("a").Error()}, note("b"),
			Status{At: at, Outcome: OutcomeInstalled, Error: note("b").Error()},
		},
		"a failure that says nothing else goes": {
			Status{At: at, Outcome: OutcomeFailed, Error: note("a").Error()}, nil, Status{},
		},
		"without one nothing changes": {
			Status{At: at, Outcome: OutcomeFailed, Error: own}, nil, Status{At: at, Outcome: OutcomeFailed, Error: own},
		},
		"what is too long loses its own text": {
			Status{At: at, Outcome: OutcomeRolledBack, Error: strings.Repeat("é", 600)}, note(strings.Repeat("n", 500)),
			Status{At: at, Outcome: OutcomeRolledBack, Error: strings.Repeat("é", (maxStatusError-1-len(leftoverNote)-501)/2) +
				"\n" + note(strings.Repeat("n", 500)).Error()},
		},
	} {
		if got := tt.st.withLeftover(tt.reason); got != tt.want {
			t.Errorf("%s: %+v, want %+v", name, got, tt.want)
		}
	}
}

// Whatever the cause says, the command with the folder's name is whole in the status.
func TestLeftoverKeepsTheCommand(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), strings.Repeat("n", 40), "data")
	writeSettingsFile(t, dataDir, `{"mode":"off"}`)
	c, _, _ := testCLI(t, dataDir)
	u, err := lookAt(c.Product, dataDir, "", c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	dir := rollbackWith(t, u, `{"`+strings.Repeat("é", 900)+`":1}`, askedName)
	if _, cause := u.damaged(); cause == nil || len(cause.Error()) < maxStatusError {
		t.Fatalf("the cause is %v, too short to prove anything", cause)
	}
	if err = c.Run(t.Context(), Args{Scheduled: true}); err == nil {
		t.Fatal("--scheduled = nil with a leftover")
	}
	st, _, err := LoadStatus(dataDir)
	if err != nil || len(st.Error) > maxStatusError || !utf8.ValidString(st.Error) ||
		!strings.HasPrefix(st.Error, leftoverNote) || !strings.HasSuffix(st.Error, removeCommand(dir)) {
		t.Errorf("status = %d bytes, %q (%v)", len(st.Error), st.Error, err)
	}
}

// What a rollback leaves after it used its point up is a finished one: nothing about it
// is damaged, and it may go.
func TestRollbackWithoutItsPointIsFinished(t *testing.T) {
	c, u := asked(t)
	dir := rollbackWith(t, u, "", askedName, stateName+begunSuffix, holdName, usedName)
	if err := u.damageIn(dir); err != nil || !u.usedUp(dir) {
		t.Errorf("damage = %v, used up = %v; want nil and true", err, u.usedUp(dir))
	}
	if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Errorf("--scheduled = %v", err)
	}
	put(t, filepath.Join(dir, pointName), "{")
	if err := u.damageIn(dir); err == nil || u.usedUp(dir) {
		t.Errorf("with a point nobody can read: damage = %v, used up = %v; want an error and false", err, u.usedUp(dir))
	}
}

// A record of an undone update that nobody can read is no leftover: the next update
// drops it, and there is nothing for an administrator to do.
func TestUnreadableRecordIsNoLeftover(t *testing.T) {
	for _, name := range []string{undoneFile, begunFile} {
		t.Run(name, func(t *testing.T) {
			c, u := asked(t)
			dir := rollbackWith(t, u, "")
			put(t, filepath.Join(dir, name), "{")
			if err := u.damageIn(dir); err != nil || !u.usedUp(dir) {
				t.Errorf("damage = %v, used up = %v; want nil and true", err, u.usedUp(dir))
			}
			if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Errorf("--scheduled = %v", err)
			}
			if st, _, err := LoadStatus(c.DataDir); err != nil || strings.Contains(st.Error, leftoverNote) {
				t.Errorf("status = %+v (%v), want no note of a leftover", st, err)
			}
		})
	}
}

// rollbackOffer puts the service's copy of a rollback point into dataDir.
func rollbackOffer(t *testing.T, dataDir string) string {
	t.Helper()
	path := filepath.Join(dataDir, RollbackName)
	put(t, path, wholePoint)
	return path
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
		"what a rollback left behind": func(t *testing.T, u *Updater) { rollbackWith(t, u, "", stateName+begunSuffix, usedName) },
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
