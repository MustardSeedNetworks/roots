// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// askedEarlier is a computer that starts with a request to install, which no run has got as
// far as counting. starts is how often the updater was started for it.
func askedEarlier(t *testing.T, req Request) (c CLI, u *Updater, starts *int) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"check"}`)
	c, _, _ = testCLI(t, dataDir)
	c.updater = func(context.Context, string) (*Updater, error) {
		return &Updater{
			Product: c.Product, Verifier: plainInstall{}, Source: latestSource{err: errors.New("no network")}, Method: plainInstall{},
			DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running,
		}, nil
	}
	starts = new(int)
	c.startUpdater = func(context.Context) error { *starts++; return nil }
	if err := SaveRequest(dataDir, req); err != nil {
		t.Fatal(err)
	}
	u, err := lookAt(c.Product, dataDir, c.Running, c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	return c, u, starts
}

func adminAsked() Request {
	return Request{Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: time.Now().Add(-time.Hour).UTC(), By: "admin"}
}

func changeNote(t *testing.T, u *Updater, change func(*askedBefore)) {
	t.Helper()
	var noted askedBefore
	path := filepath.Join(u.runningDir(), askedBeforeName)
	err := readPrivate(u.runningDir(), askedBeforeName, u.DataDirTrust, &noted)
	if err == nil {
		change(&noted)
		err = writePrivate(path, noted)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// repeatedRun is one of them, five minutes after the last.
func repeatedRun(t *testing.T, c CLI, u *Updater) {
	t.Helper()
	if exists(filepath.Join(u.runningDir(), askedBeforeName)) {
		changeNote(t, u, func(n *askedBefore) { n.Noted = n.Noted.Add(-settleEvery) })
	}
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
		t.Errorf("Run = %v", err)
	}
}

// The computer was switched off during the download. The runs after the start begin it once
// more, and a download that never ends is not begun every few minutes, but after each start.
func TestARequestFromBeforeAStartIsTakenUpOnce(t *testing.T) {
	c, u, starts := askedEarlier(t, adminAsked())
	for boot := 1; boot <= 2; boot++ {
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil || *starts != boot-1 {
			t.Fatalf("start %d: the first run = %v and started the updater, though the network may not be there: %d times in all", boot, err, *starts)
		}
		for range 5 {
			repeatedRun(t, c, u)
		}
		if *starts != boot {
			t.Errorf("start %d: the updater was started %d times in all, want once after each", boot, *starts)
		}
		req, found, err := PendingRequest(c.DataDir)
		if err != nil || !found || u.tries(req) != 0 {
			t.Errorf("start %d: the request waits: %t, %v, counted %d times; want it not counted", boot, found, err, u.tries(req))
		}
		changeSettling(t, u, func(s *settling) { s.Boot = "another" })
	}
}

func TestOnlyWhatAnAdministratorAskedForBeforeAStartIsTakenUp(t *testing.T) {
	automatic, old, back := adminAsked(), adminAsked(), adminAsked()
	automatic.Trigger = TriggerAutomatic
	old.RequestedAt = time.Now().Add(-packagesPatience - time.Hour).UTC()
	back.Action, back.Version = ActionRollback, "1.1.0"
	for name, req := range map[string]Request{"an automatic one": automatic, "one from long ago": old, "a rollback": back} {
		t.Run(name, func(t *testing.T) {
			c, u, starts := askedEarlier(t, req)
			for range 3 {
				repeatedRun(t, c, u)
			}
			if *starts != 0 {
				t.Errorf("the updater was started %d times", *starts)
			}
		})
	}
	t.Run("one made since", func(t *testing.T) {
		c, u, starts := askedEarlier(t, adminAsked())
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
			t.Fatal(err)
		}
		since := adminAsked()
		since.RequestedAt = time.Now().UTC()
		if err := SaveRequest(c.DataDir, since); err != nil {
			t.Fatal(err)
		}
		repeatedRun(t, c, u)
		if *starts != 0 {
			t.Error("it has started the updater itself, and did so again")
		}
	})
	t.Run("the updater is at it", func(t *testing.T) {
		c, u, starts := askedEarlier(t, adminAsked())
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
			t.Fatal(err)
		}
		ended, err := u.holdRunning()
		if err != nil {
			t.Fatal(err)
		}
		repeatedRun(t, c, u)
		if *starts != 0 {
			t.Error("the updater was started beside the one that is running")
		}
		ended()
		if repeatedRun(t, c, u); *starts != 1 {
			t.Errorf("once that one was ended, the updater was started %d times", *starts)
		}
	})
}

// The computer starts again after the first run has noted the request and before a later one
// raises it.
func TestANoteFromBeforeAnotherStartRaisesNothing(t *testing.T) {
	c, u, starts := askedEarlier(t, adminAsked())
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
		t.Fatal(err)
	}
	changeSettling(t, u, func(s *settling) { s.Boot = "another" })
	changeNote(t, u, func(n *askedBefore) { n.Boot, n.Noted = "another", n.Noted.Add(-time.Hour) })
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil || *starts != 0 {
		t.Errorf("the first run after the second start = %v, and started the updater %d times", err, *starts)
	}
	if repeatedRun(t, c, u); *starts != 1 {
		t.Errorf("the run after it: the updater was started %d times in all, want once", *starts)
	}
}

// The clock is set some time after the start, forwards or back.
func TestAClockThatIsSetLateDecidesNothingForGood(t *testing.T) {
	const year = 365 * 24 * time.Hour
	for name, tc := range map[string]struct {
		asked time.Duration // how long ago, by the clock that is right
		wrong time.Duration // how far off the clock is at the start
		want  int
	}{
		"behind, and the request is fresh":     {asked: time.Hour, wrong: -year, want: 1},
		"behind, and the request is old":       {asked: 3 * packagesPatience, wrong: -year},
		"far ahead, and the request is fresh":  {asked: time.Hour, wrong: year, want: 1},
		"far ahead, and the request is old":    {asked: 3 * packagesPatience, wrong: year},
		"right, and the request is years back": {asked: year},
	} {
		t.Run(name, func(t *testing.T) {
			// The clock here cannot be set, so the request and the note are.
			req := adminAsked()
			req.RequestedAt = time.Now().Add(-tc.asked - tc.wrong).UTC()
			c, u, starts := askedEarlier(t, req)
			for range 2 {
				repeatedRun(t, c, u)
			}
			if tc.wrong != 0 && *starts != 0 {
				t.Errorf("by a wrong clock the updater was started %d times", *starts)
			}
			req.RequestedAt = time.Now().Add(-tc.asked).UTC()
			if err := SaveRequest(c.DataDir, req); err != nil {
				t.Fatal(err)
			}
			changeNote(t, u, func(n *askedBefore) { n.Request, n.Noted = req, n.Noted.Add(-tc.wrong) })
			for range 2 {
				repeatedRun(t, c, u)
			}
			if *starts != tc.want {
				t.Errorf("once the clock was right, the updater was started %d times, want %d", *starts, tc.want)
			}
		})
	}
}

// Nothing has failed while the request waits for a later run, and an update that somebody
// starts meanwhile is not held up.
func TestTheStatusStaysWhileARequestFromBeforeAStartWaits(t *testing.T) {
	c, u, starts := askedEarlier(t, adminAsked())
	before := StatusFor(time.Now().Add(-48*time.Hour), "1.1.0", c.Running, nil)
	if err := SaveStatus(c.DataDir, before); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
		t.Fatal(err)
	}
	_, waits, err := PendingRequest(c.DataDir)
	if st, _, loadErr := LoadStatus(c.DataDir); err != nil || loadErr != nil || !waits || !reflect.DeepEqual(st, before) {
		t.Errorf("the status is %+v, %v, and the request waits: %t, %v; want %+v", st, loadErr, waits, err, before)
	}
	_ = c.Run(t.Context(), Args{Scheduled: true}) // there is no network, which answers it
	if st, _, loadErr := LoadStatus(c.DataDir); loadErr != nil || st.Outcome != OutcomeFailed {
		t.Errorf("a run in between did not take the request: %+v, %v", st, loadErr)
	}
	if repeatedRun(t, c, u); *starts != 0 {
		t.Errorf("after that the updater was started %d times for a request that is answered", *starts)
	}
}

// The run after an update that was cut off is often the new release already.
func TestTheStatusNamesTheReleaseBeforeAnUpdateThatWasCutOff(t *testing.T) {
	for _, running := range []string{"1.2.0", "1.3.0"} {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, _, _ := testCLI(t, dataDir)
		c.Running = running
		cutOff(t, &c, dataDir, running, nil)
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
			t.Fatal(err)
		}
		if st, _, err := LoadStatus(dataDir); err != nil || st.From != "1.2.0" || st.To != "1.3.0" {
			t.Errorf("with %s installed, the status is %+v, %v; want from 1.2.0 to 1.3.0", running, st, err)
		}
	}
}
