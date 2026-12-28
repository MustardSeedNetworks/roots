// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/startsign"
)

// starting is process 7, which says step and has said so beat times.
func starting(step string, beat int64) seen {
	return seen{Running: true, PID: 7, Created: 1, Sign: startsign.Sign{PID: 7, Created: 1, Step: step, Beat: beat}}
}

func serving(s seen) seen { s.Sign.Serves = true; return s }

func TestAStartIsFollowedUntilItServesOrFails(t *testing.T) {
	const minute = time.Minute
	of := func(pid int, created int64) seen {
		s := serving(starting("", 1))
		s.PID, s.Created = pid, created
		return s
	}
	for name, test := range map[string]struct {
		look func(after time.Duration) seen
		took time.Duration
		want string // of the error, or empty if it serves
	}{
		"serves at once": {func(time.Duration) seen { return serving(starting("", 1)) }, 0, ""},
		"serves, and Windows does not say yet that it runs": {func(after time.Duration) seen {
			s := serving(starting("", 1))
			s.Running = after >= 2*time.Second
			return s
		}, 2 * time.Second, ""},
		"changes its database for 20 minutes": {func(after time.Duration) seen {
			if after >= 20*minute {
				return serving(starting("", 1000))
			}
			return starting("updating the database", int64(after/(50*time.Second)))
		}, 20 * minute, ""},
		"gets on for ever": {func(after time.Duration) seen { return starting("updating the database", int64(after)) },
			startsign.Limit, "still starting after 30m0s. It was at: updating the database"},
		"hangs at a step": {func(time.Duration) seen { return starting("updating the database", 3) },
			startsign.Silence, "says nothing about its start for 1m0s. It was at: updating the database"},
		"never says a thing": {func(time.Duration) seen { return seen{Running: true, PID: 7, Created: 1} }, startsign.Silence, "says nothing"},
		"stops": {func(after time.Duration) seen {
			return seen{Stopped: after >= time.Second, PID: 7, Created: 1}
		}, time.Second, "it stopped"},
		"Windows starts it again": {func(after time.Duration) seen {
			if after >= time.Second {
				return of(8, 2)
			}
			return starting("", 1)
		}, time.Second, "process 7 ended"},
		"Windows starts it again with the same number": {func(after time.Duration) seen {
			if after >= time.Second {
				return of(7, 2)
			}
			return starting("", 1)
		}, time.Second, "process 7 ended"},
		"an earlier process with that number has served": {func(time.Duration) seen { return of(7, 2) }, startsign.Silence, "says nothing"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				begun := time.Now()
				served, err := followStart(func() (seen, error) { return test.look(time.Since(begun)), nil })
				if took := time.Since(begun); took != test.took {
					t.Errorf("took %s, want %s", took, test.took)
				}
				if test.want == "" && (err != nil || !served.Sign.Serves) || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
					t.Errorf("followStart = %+v, %v; want %q", served, err, test.want)
				}
			})
		})
	}
}

// What an upgrade leaves behind if the new version does not come up.
func TestAFailedStartIsUndoneUnlessTheDataHaveChanged(t *testing.T) {
	const changes = "changes the data"
	for name, test := range map[string]struct {
		broken []string
		first  bool
		stays  bool
	}{
		"does not start":                                   {broken: []string{"launch"}},
		"ends after it served":                             {broken: []string{"fails later"}},
		"does not start, with the data changed":            {broken: []string{"launch", changes}, stays: true},
		"ends after it served, with the data changed":      {broken: []string{"fails later", changes}, stays: true},
		"does not start, with new data, a first one":       {broken: []string{"launch", changes}, first: true},
		"ends after it served, with new data, a first one": {broken: []string{"fails later", changes}, first: true},
	} {
		c := &computer{broken: test.broken}
		if !test.first {
			c.svc, c.older = &serviceState{operators, startAuto, true}, true
		}
		if ok := c.upgrade(""); ok != test.stays {
			t.Errorf("%s: the installation succeeds: %t, want %t", name, ok, test.stays)
		}
		switch {
		case test.stays:
			if c.svc == nil || c.older || c.svc.Running || c.started == nil || !c.started.Down {
				t.Errorf("%s: older %t, service %+v, note %+v", name, c.older, c.svc, c.started)
			}
			if len(c.told) != 1 || !strings.Contains(c.told[0], "Do not install the earlier version again") {
				t.Errorf("%s: told %q", name, c.told)
			}
			if !c.svc.Settings.equal(operators) || c.kept != nil {
				t.Errorf("%s: the settings are %+v, notes %+v", name, c.svc.Settings, c.kept)
			}
		case test.first && c.svc != nil, !test.first && (c.svc == nil || !c.older || !c.svc.Running), c.started != nil, len(c.told) != 0:
			t.Errorf("%s: older %t, service %+v, note %+v, told %q", name, c.older, c.svc, c.started, c.told)
		}
	}
}

func TestAServiceThatWasStoppedIsNotTried(t *testing.T) {
	for _, start := range []startType{startAuto, startManual, startDisabled} {
		c := &computer{svc: &serviceState{operators, start, false}, older: true}
		if ok := c.upgrade(""); !ok || c.processes != 0 || c.older || c.svc.Start != start {
			t.Errorf("start type %d: ok %t, %d processes, service %+v", start, ok, c.processes, c.svc)
		}
		// The next upgrade must not take it for one that waits for its first start.
		if ok := c.upgrade(""); !ok || c.processes != 0 {
			t.Errorf("start type %d, the next upgrade: ok %t, %d processes", start, ok, c.processes)
		}
	}
}

func TestOnlyWhatThisInstallationStartedIsStopped(t *testing.T) {
	older := func() *computer {
		return &computer{svc: &serviceState{operators, startAuto, true}, older: true, started: &startNote{Command: "older"}}
	}
	c := older()
	if err := keep(c, io.Discard); err != nil || c.started != nil {
		t.Errorf("the note of an earlier installation after keep: %+v, %v", c.started, err)
	}

	c = older()
	c.started.Command = "newer"
	if err := stopStarted(c, io.Discard); err != nil || !c.svc.Running || c.started != nil {
		t.Errorf("another version's service: running %t, note %+v, %v", c.svc.Running, c.started, err)
	}
	if err := stopStarted(c, io.Discard); err != nil || !c.svc.Running {
		t.Errorf("without a note: running %t, %v", c.svc.Running, err)
	}
}

// After a cut, or a Cancel during the wait, Windows undoes the upgrade in any case.
func TestAnUndoingSaysThatTheDataHaveChanged(t *testing.T) {
	for name, changed := range map[string]bool{"changed": true, "as they were": false} {
		c := &computer{svc: &serviceState{operators, startAuto, true}, started: &startNote{Command: "newer"}, changed: changed,
			kept: &notes{serviceState: serviceState{operators, startAuto, true}, Stage: stageWritten}}
		err := stopStarted(c, io.Discard)
		if (err != nil) != changed || changed && !strings.Contains(err.Error(), "run the new installer again") || c.svc.Running || c.started != nil {
			t.Errorf("data %s: running %t, note %+v, %v", name, c.svc.Running, c.started, err)
		}
	}
}

func TestAnInstallEndsBeforeAnythingChangesIfTheLastNoteStays(t *testing.T) {
	c := &noteStays{computer{svc: &serviceState{operators, startAuto, true}, older: true}}
	if err := keep(c, io.Discard); !errors.Is(err, errBroken) || !c.svc.Running || c.kept != nil {
		t.Errorf("keep = %v, running %t, notes %+v", err, c.svc.Running, c.kept)
	}
}

type noteStays struct{ computer }

func (*noteStays) dropStartNote() error { return errBroken }
