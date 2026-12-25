// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/winservice"
)

const (
	pending = winservice.StartPending
	runs    = winservice.Running
	stopped = winservice.Stopped
)

func TestFollowStart(t *testing.T) {
	t.Parallel()
	const own, other = 12, 34
	refused := errors.New("another program answers")
	at := func(states map[time.Duration]serviceStatus) func(time.Duration) serviceStatus {
		return func(now time.Duration) serviceStatus {
			var latest time.Duration
			for from := range states {
				if from <= now && from >= latest {
					latest = from
				}
			}
			return states[latest]
		}
	}
	is := func(state winservice.State) func(time.Duration) serviceStatus {
		return at(map[time.Duration]serviceStatus{0: {State: state, PID: own}})
	}
	nothing := func(time.Duration) (instance.Info, error) { return instance.Info{}, errors.New("no lock yet") }
	listens := func(pid int, from time.Duration) func(time.Duration) (instance.Info, error) {
		return func(now time.Duration) (instance.Info, error) {
			if now < from {
				return instance.Info{PID: pid}, nil
			}
			return instance.Info{PID: pid, Port: 8443}, nil
		}
	}
	// getsOn has a sign of life every 50 seconds until then, and listens after that.
	getsOn := func(pid int, until time.Duration) func(time.Duration) (instance.Info, error) {
		return func(now time.Duration) (instance.Info, error) {
			if now >= until {
				return instance.Info{PID: pid, Port: 8443}, nil
			}
			return instance.Info{PID: pid, Starting: instance.Starting{Step: "updating the database", Beat: 1 + int64(now/(50*time.Second))}}, nil
		}
	}

	for name, tc := range map[string]struct {
		status    func(time.Duration) serviceStatus
		published func(time.Duration) (instance.Info, error)
		ask       error
		took      time.Duration
		fails     bool
		says      string
	}{
		"answers at once":     {status: is(runs), published: listens(own, 0), says: "runs and answers"},
		"answers after a bit": {status: is(runs), published: listens(own, 40*time.Second), took: 40 * time.Second, says: "runs and answers"},
		"refuses": {
			status: at(map[time.Duration]serviceStatus{0: {State: pending, PID: own}, 2 * time.Second: {State: stopped, ExitCode: 1}}),
			took:   2 * time.Second, fails: true, says: "Stopped (exit code 1)",
		},
		"stops for an operator, with code 0": {status: at(map[time.Duration]serviceStatus{0: {State: stopped}}), fails: true, says: "Stopped (exit code 0)"},
		"runs and then ends": {
			status: at(map[time.Duration]serviceStatus{0: {State: runs, PID: own}, time.Second: {State: stopped, ExitCode: 1}}),
			took:   time.Second, fails: true, says: "Stopped",
		},
		"is started again and answers then": {
			status:    at(map[time.Duration]serviceStatus{0: {State: runs, PID: own}, 10 * time.Second: {State: runs, PID: other}}),
			published: listens(other, 0),
			took:      10 * time.Second, fails: true, says: "process 12 ended, and the service was started again",
		},
		"does not say where it listens": {status: is(runs), took: time.Minute, says: "has not said where it listens"},
		"another holder has the lock":   {status: is(runs), published: listens(other, 0), took: time.Minute, says: "has not said where it listens"},
		"another program answers":       {status: is(runs), published: listens(own, 0), ask: refused, took: time.Minute, says: "could not be confirmed to answer: another program answers"},
		"comes to run late, then answers": {
			status:    at(map[time.Duration]serviceStatus{0: {State: pending, PID: own}, 290 * time.Second: {State: runs, PID: own}}),
			published: listens(own, 340*time.Second), took: 340 * time.Second, says: "runs and answers",
		},
		"never comes to run":                    {status: is(pending), took: 5 * time.Minute, fails: true, says: "end process 12 in Task Manager, and run the installer again"},
		"gets on for long while it runs":        {status: is(runs), published: getsOn(own, 20*time.Minute), took: 20 * time.Minute, says: "runs and answers"},
		"gets on for long before it runs":       {status: is(pending), published: getsOn(own, 20*time.Minute), took: 20 * time.Minute, says: "runs and answers"},
		"runs and gets on without an end":       {status: is(runs), published: getsOn(own, time.Hour), took: StartLimit, says: "still starting: updating the database"},
		"starts and gets on without an end":     {status: is(pending), published: getsOn(own, time.Hour), took: StartLimit, fails: true, says: "after 30m0s"},
		"signs of another process do not count": {status: is(runs), published: getsOn(other, time.Hour), took: time.Minute, says: "has not said where it listens"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				begun := time.Now()
				published := tc.published
				if published == nil {
					published = nothing
				}
				note, err := startWatch{
					status:    func() (serviceStatus, error) { return tc.status(time.Since(begun)), nil },
					published: func() (instance.Info, error) { return published(time.Since(begun)) },
					ask:       func(context.Context, instance.Info) error { return tc.ask },
				}.follow(t.Context())
				if (err != nil) != tc.fails {
					t.Fatalf("follow = %q, %v; want failure %v", note, err, tc.fails)
				}
				if err != nil {
					note = err.Error()
				}
				if !strings.Contains(note, tc.says) {
					t.Errorf("it says %q, want %q", note, tc.says)
				}
				if took := time.Since(begun); took != tc.took {
					t.Errorf("it took %s, want %s", took, tc.took)
				}
			})
		})
	}
}

func TestFollowStartEndsWithItsCaller(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := startWatch{
		status:    func() (serviceStatus, error) { return serviceStatus{State: runs, PID: 1}, nil },
		published: func() (instance.Info, error) { return instance.Info{}, nil },
	}.follow(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("follow = %v, want it cancelled", err)
	}
}

func TestFollowExitCodeAndLine(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		note string
		err  error
		code int
		line string
	}{
		"started": {note: "runs and answers", code: 0, line: "Widget runs and answers\n"},
		"failed":  {err: errors.New("the service is Stopped\n(exit code 1)"), code: 1, line: "Widget did not start: the service is Stopped | (exit code 1)\n"},
	} {
		var out strings.Builder
		if code := (StartedService{Name: "Widget"}).outcome(&out, tc.note, tc.err); code != tc.code || out.String() != tc.line {
			t.Errorf("%s: exit code %d and %q, want %d and %q", name, code, out.String(), tc.code, tc.line)
		}
	}
}

func TestOneLine(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"plain":                        "plain",
		"refused\r\nRun this:\n\nx":    "refused | Run this: | x",
		"a\x1b[2Jb\tc":                 "a (2Jb c",
		"ask [::1]:8443":               "ask (::1):8443",
		strings.Repeat("ä", maxLine+1): strings.Repeat("ä", maxLine) + "...",
	} {
		if got := oneLine(text); got != want {
			t.Errorf("oneLine(%q) = %q, want %q", text, got, want)
		}
	}
}
