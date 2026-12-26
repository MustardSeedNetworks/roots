// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// With nothing to finish only the first run after a boot writes anything. The later ones
// write no file, take no lock that leaves one, and say nothing.
func TestARepeatedSettleRunWithNothingToDoOnlyReads(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"off"}`)
	c, out, log := testCLI(t, dataDir)
	place := filepath.Dir(dataDir)
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
		t.Fatal(err)
	}
	before := listing(t, place)
	if !strings.Contains(before, settlingName) {
		t.Fatalf("the first run left no record of this boot:\n%s", before)
	}
	out.Reset()
	log.Reset()
	for range 3 {
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
			t.Fatal(err)
		}
	}
	if after := listing(t, place); after != before {
		t.Errorf("the files changed from\n%s\nto\n%s", before, after)
	}
	if out.Len()+log.Len() > 0 {
		t.Errorf("a run with nothing to do said %q and logged %q", out, log)
	}
}

// An update that cannot be finished is tried three times in a row and then once an hour, and
// the status names the time.
func TestAnUpdateThatCannotBeFinishedIsTriedLessOften(t *testing.T) {
	c, u, tries := cannotFinish(t)
	for want := 1; want <= settleSoon; want++ {
		if err := c.Run(t.Context(), Args{Settle: true}); err == nil || *tries != want {
			t.Fatalf("run %d = %v after %d tries", want, err, *tries)
		}
	}
	st, _, err := LoadStatus(c.DataDir)
	if err != nil || time.Until(st.NextTry) < settleLater-time.Minute {
		t.Errorf("status = %+v, %v; want when the next try is", st, err)
	}
	if err = c.Run(t.Context(), Args{Settle: true}); err != nil || *tries != settleSoon {
		t.Fatalf("the run after that = %v, and there were %d tries", err, *tries)
	}
	if err = c.Run(t.Context(), Args{Scheduled: true}); err == nil || *tries != settleSoon+1 {
		t.Errorf("the nightly run = %v, and there were %d tries; it always tries", err, *tries)
	}
	changeSettling(t, u, func(s *settling) { s.Last = s.Last.Add(-settleLater) })
	if err = c.Run(t.Context(), Args{Settle: true}); err == nil || *tries != settleSoon+2 {
		t.Errorf("an hour later the run = %v, and there were %d tries", err, *tries)
	}
	changeSettling(t, u, func(s *settling) { s.Boot = "another" })
	if err = c.Run(t.Context(), Args{Settle: true}); err == nil || *tries != settleSoon+3 {
		t.Errorf("after a boot the run = %v, and there were %d tries", err, *tries)
	}
	if s := settlingNow(t, u); s.Tries != 1 {
		t.Errorf("%d tries are counted since the boot, want 1", s.Tries)
	}
}

// A service that was stopped just now does not wait because an older update is stuck.
func TestANewStopStartsTheCountOfTriesAnew(t *testing.T) {
	c, u, tries := cannotFinish(t)
	for range settleSoon {
		_ = c.Run(t.Context(), Args{Settle: true})
	}
	private, err := u.ownRunningDir()
	if err != nil {
		t.Fatal(err)
	}
	if err = private.Close(); err != nil {
		t.Fatal(err)
	}
	u.noteStop(t.Context())
	if err = c.Run(t.Context(), Args{Settle: true}); err == nil || *tries != settleSoon+1 {
		t.Errorf("Run = %v after %d tries, want one more", err, *tries)
	}
	if s := settlingNow(t, u); s.Tries != 1 {
		t.Errorf("%d tries are counted since the stop, want 1", s.Tries)
	}
}

// Once it is finished, whoever did that, the count starts anew.
func TestTheCountOfTriesEndsWithTheUpdate(t *testing.T) {
	c, u, _ := cannotFinish(t)
	for range settleSoon {
		_ = c.Run(t.Context(), Args{Settle: true})
	}
	work, _, found := u.cutShortUpdate()
	if !found {
		t.Fatal("no update is open")
	}
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
		t.Fatal(err)
	}
	if s := settlingNow(t, u); s.Tries != 0 {
		t.Errorf("%d tries are still counted", s.Tries)
	}
}

// An undoing that was put off leaves the service running. The repeated run does not stop it
// for another try as long as somebody has the data, also if it cannot count. An update that
// is still open does not wait for that: its service is the one that has to come up.
func TestARepeatedRunDoesNotStopAServiceThatWasStartedAgain(t *testing.T) {
	for _, outcome := range []Outcome{OutcomeFailed, OutcomeUnsettled} {
		for _, counted := range []bool{true, false} {
			t.Run(string(outcome)+map[bool]string{false: ", not counted"}[counted], func(t *testing.T) {
				c, u, tries := cannotFinish(t)
				_ = c.Run(t.Context(), Args{Settle: true})
				if !counted {
					// Nothing can take the place of a directory that is not empty.
					record := filepath.Join(u.runningDir(), settlingName)
					if err := errors.Join(os.Remove(record), os.MkdirAll(filepath.Join(record, "x"), 0o700)); err != nil {
						t.Fatal(err)
					}
				}
				if err := SaveStatus(c.DataDir, Status{At: time.Now(), Outcome: outcome, From: "1.2.0", To: "1.3.0"}); err != nil {
					t.Fatal(err)
				}
				lock, err := instance.Acquire(c.LockDir)
				if err != nil {
					t.Fatal(err)
				}
				_ = c.Run(t.Context(), Args{Settle: true})
				if err = lock.Release(); err != nil {
					t.Error(err)
				}
				if again := *tries == 2; again != (outcome == OutcomeUnsettled) {
					t.Errorf("there were %d tries", *tries)
				}
			})
		}
	}
}

// cannotFinish is an update that was cut off and that no run can finish. tries counts them.
func cannotFinish(t *testing.T) (c CLI, u *Updater, tries *int) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"off"}`)
	c, _, _ = testCLI(t, dataDir)
	cutOff(t, &c, dataDir, "1.2.0", errors.New("the package manager is broken"))
	c.DaemonHealth = func(context.Context, string) error { return errors.New("it is down") }
	tries = new(int)
	build := c.updater
	c.Extend = func(context.Context, *Updater) func() error {
		*tries++
		return func() error { return nil }
	}
	c.updater = func(ctx context.Context, source string) (*Updater, error) {
		made, err := build(ctx, source)
		made.Health, made.holderWait = c.DaemonHealth, 20*time.Millisecond
		return made, err
	}
	u, err := lookAt(c.Product, dataDir, "", c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	return c, u, tries
}

func settlingNow(t *testing.T, u *Updater) settling {
	t.Helper()
	var s settling
	if err := readPrivate(u.runningDir(), settlingName, u.DataDirTrust, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func changeSettling(t *testing.T, u *Updater, change func(*settling)) {
	t.Helper()
	s := settlingNow(t, u)
	change(&s)
	if err := u.saveSettling(s); err != nil {
		t.Fatal(err)
	}
}
