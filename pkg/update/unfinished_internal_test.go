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
