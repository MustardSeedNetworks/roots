// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

var errDown = &update.StarterError{State: update.StarterFailed, Name: "widget-update.path"}

// starterStub is the updater's starter on the host. down is why it would not take a
// request; asked and start, if set, run on a question and on a request.
type starterStub struct {
	down    error
	asked   func()
	start   func() error
	started atomic.Int32
}

func (s *starterStub) Check(context.Context) error {
	if s.asked != nil {
		s.asked()
	}
	return s.down
}

func (s *starterStub) Start(context.Context) error {
	s.started.Add(1)
	if s.start == nil {
		return nil
	}
	return s.start()
}

type requestsFixture struct {
	*update.Requests
	dir     string
	starter *starterStub
	log     *bytes.Buffer
}

func newRequests(t *testing.T) requestsFixture {
	t.Helper()
	f := requestsFixture{dir: t.TempDir(), starter: &starterStub{}, log: &bytes.Buffer{}}
	f.Requests = update.NewRequests(f.dir, "1.1.0", f.starter, slog.New(slog.NewTextHandler(f.log, nil)))
	return f
}

func (f requestsFixture) wantWaiting(t *testing.T, want bool) {
	t.Helper()
	if req, waiting, err := update.PendingRequest(f.dir); err != nil || waiting != want {
		t.Errorf("waiting = %v, %+v (%v), want %v", waiting, req, err, want)
	}
}

func (f requestsFixture) wantDown(t *testing.T, want *update.StarterError) {
	t.Helper()
	last, _, err := update.LoadStatus(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if down := f.Down(t.Context(), last); down != want {
		t.Errorf("Down() = %v, want %v", down, want)
	}
}

func (f requestsFixture) wantLogged(t *testing.T, event string) {
	t.Helper()
	if !strings.Contains(f.log.String(), "event="+event) {
		t.Errorf("no %s in the log: %s", event, f.log)
	}
}

// blockRequest puts something in the way that can be neither read nor removed.
func (f requestsFixture) blockRequest(t *testing.T) {
	t.Helper()
	path := filepath.Join(f.dir, update.RequestName)
	if err := errors.Join(os.RemoveAll(path), os.MkdirAll(filepath.Join(path, "in-the-way"), 0o700)); err != nil {
		t.Error(err)
	}
}

// eachAsked runs test for an install and for a rollback.
func eachAsked(t *testing.T, test func(t *testing.T, f requestsFixture, req update.Request)) {
	t.Helper()
	for _, req := range []update.Request{
		{Action: update.ActionInstall, By: "admin"},
		{Action: update.ActionRollback, By: "admin", Version: "1.0.0"},
	} {
		t.Run(string(req.Action), func(t *testing.T) { test(t, newRequests(t), req) })
	}
}

func TestAskStartsTheUpdaterOnTheRequest(t *testing.T) {
	eachAsked(t, func(t *testing.T, f requestsFixture, req update.Request) {
		f.starter.start = func() error {
			saved, waiting, err := update.PendingRequest(f.dir)
			if err != nil || !waiting || saved.Trigger != update.TriggerRequest || time.Since(saved.RequestedAt) > time.Minute {
				t.Errorf("at the start %+v waits: %v (%v)", saved, waiting, err)
			}
			return nil
		}
		if err := f.Ask(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		if err := f.Ask(t.Context(), req); !errors.Is(err, update.ErrRequestWaiting) {
			t.Errorf("a second one: %v, want ErrRequestWaiting", err)
		}
		if n := f.starter.started.Load(); n != 1 {
			t.Errorf("started %d times, want once", n)
		}
		f.wantWaiting(t, true)
		f.wantDown(t, nil)
	})
}

// Nothing is saved that no updater would take, and it can be asked for again.
func TestAskIsRefusedWhereNothingTakesIt(t *testing.T) {
	eachAsked(t, func(t *testing.T, f requestsFixture, req update.Request) {
		f.starter.down = errDown
		if down, ok := errors.AsType[*update.StarterError](f.Ask(t.Context(), req)); !ok || down != errDown {
			t.Errorf("Ask() = %v, want %v", down, errDown)
		}
		if f.starter.started.Load() != 0 {
			t.Error("the updater was started")
		}
		f.wantWaiting(t, false)
		f.wantDown(t, errDown)
		f.wantLogged(t, "update.trigger_failed")

		f.starter.down = nil
		f.wantDown(t, nil)
		if err := f.Ask(t.Context(), req); err != nil {
			t.Errorf("asked again: %v", err)
		}
	})
}

// The daily run would take a request that is left behind.
func TestAskWithdrawsWhatDoesNotStart(t *testing.T) {
	eachAsked(t, func(t *testing.T, f requestsFixture, req update.Request) {
		f.starter.start = func() error { return errDown }
		if err := f.Ask(t.Context(), req); !errors.Is(err, errDown) || errors.Is(err, update.ErrRequestKept) {
			t.Errorf("Ask() = %v, want %v", err, errDown)
		}
		f.wantWaiting(t, false)
		f.wantDown(t, errDown)
		if err := update.SaveStatus(f.dir, update.Status{
			At: time.Now().Add(time.Second), Outcome: update.OutcomeUpToDate, From: "1.1.0",
		}); err != nil {
			t.Fatal(err)
		}
		f.wantDown(t, nil) // the updater has run since
	})
}

func TestAskForgetsAnEarlierFailure(t *testing.T) {
	f := newRequests(t)
	req := update.Request{Action: update.ActionInstall}
	f.starter.start = func() error { return errDown }
	if err := f.Ask(t.Context(), req); err == nil {
		t.Fatal("Ask() succeeded")
	}
	f.starter.start = nil
	if err := f.Ask(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	f.wantDown(t, nil)
}

// The updater has the request, so the update is under way whatever the start said.
func TestAskStartsAfterAll(t *testing.T) {
	eachAsked(t, func(t *testing.T, f requestsFixture, req update.Request) {
		f.starter.start = func() error {
			if _, taken, err := update.TakeRequest(f.dir); err != nil || !taken {
				t.Errorf("taken = %v (%v)", taken, err)
			}
			return errDown
		}
		if err := f.Ask(t.Context(), req); err != nil {
			t.Errorf("Ask() = %v, want none", err)
		}
		f.wantDown(t, nil)
		f.wantLogged(t, "update.start_unclear")
	})
}

// A request that is still there must not be told as withdrawn.
func TestAskSaysThatTheRequestIsStillThere(t *testing.T) {
	eachAsked(t, func(t *testing.T, f requestsFixture, req update.Request) {
		f.starter.start = func() error {
			f.blockRequest(t)
			return errDown
		}
		err := f.Ask(t.Context(), req)
		if _, starter := errors.AsType[*update.StarterError](err); starter || !errors.Is(err, update.ErrRequestKept) {
			t.Errorf("Ask() = %v, want only ErrRequestKept", err)
		}
		f.wantLogged(t, "update.trigger_failed")
	})
}

// A browser that goes away stops neither the question nor the start.
func TestAskOutlivesItsCaller(t *testing.T) {
	f := newRequests(t)
	starter := &contextStarter{t: t}
	f.Requests = update.NewRequests(f.dir, "1.1.0", starter, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.Ask(ctx, update.Request{Action: update.ActionInstall}); err != nil || starter.calls != 2 {
		t.Errorf("Ask() = %v after %d calls, want none after 2", err, starter.calls)
	}
	if f.Raise(ctx); starter.calls != 4 {
		t.Errorf("%d calls after Raise, want 4", starter.calls)
	}
}

// Without a saved request the updater would run for nothing, and the caller would
// take the update to be under way.
func TestStartNeedsASavedRequest(t *testing.T) {
	f := newRequests(t)
	if err := f.Start(t.Context()); err == nil || f.starter.started.Load() != 0 {
		t.Errorf("Start() = %v, started %d times; want an error and none", err, f.starter.started.Load())
	}
	if err := f.Save(t.Context(), update.Request{Action: update.ActionInstall}); err != nil {
		t.Fatal(err)
	}
	// A file watch takes it before the service gets to Start.
	if _, taken, err := update.TakeRequest(f.dir); err != nil || !taken {
		t.Fatalf("taken = %v (%v)", taken, err)
	}
	if err := f.Start(t.Context()); err != nil {
		t.Errorf("Start() = %v on a request the updater has, want none", err)
	}
	if err := f.Start(t.Context()); err == nil {
		t.Error("the same request was started twice")
	}
}

func TestAskSaysThatTheFileFails(t *testing.T) {
	f := newRequests(t)
	f.blockRequest(t)
	if err := f.Ask(t.Context(), update.Request{Action: update.ActionInstall}); !errors.Is(err, update.ErrRequestFile) {
		t.Errorf("Ask() = %v, want ErrRequestFile", err)
	}
}

// A run ends while an administrator asks. Whichever comes first, one install is left
// waiting, and nothing is recorded as failed.
func TestAskWhileRaising(t *testing.T) {
	for range 20 {
		f := newRequests(t)
		f.saveWaiting(t, update.Request{Action: update.ActionInstall, By: "earlier"})
		raised := make(chan struct{})
		go func() {
			defer close(raised)
			f.Raise(context.WithoutCancel(t.Context()))
		}()
		if err := f.Ask(t.Context(), update.Request{Action: update.ActionInstall}); !errors.Is(err, update.ErrRequestWaiting) {
			t.Errorf("Ask() = %v, want ErrRequestWaiting", err)
		}
		<-raised
		if req, waiting, err := update.PendingRequest(f.dir); err != nil || !waiting || req.By != "earlier" {
			t.Errorf("waiting %v: %+v (%v), want the earlier one", waiting, req, err)
		}
		if n := f.starter.started.Load(); n != 1 {
			t.Errorf("started %d times, want once", n)
		}
		if _, attempted, err := update.LoadStatus(f.dir); err != nil || attempted {
			t.Errorf("an attempt is recorded (%v)", err)
		}
	}
}

type contextStarter struct {
	t     *testing.T
	calls int
}

func (c *contextStarter) Check(ctx context.Context) error { return c.Start(ctx) }

func (c *contextStarter) Start(ctx context.Context) error {
	c.calls++
	if ctx.Err() != nil {
		c.t.Error("the caller's end reached the host")
	}
	return nil
}

// The system can take seconds to answer the page. A request must not wait for that.
func TestDownHoldsNoRequestUp(t *testing.T) {
	f := newRequests(t)
	asked := false
	f.starter.asked = func() {
		if asked {
			return
		}
		asked = true
		done := make(chan error, 1)
		go func() {
			done <- f.Ask(context.WithoutCancel(t.Context()), update.Request{Action: update.ActionInstall})
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the question holds the request up")
		}
	}
	f.wantDown(t, nil)
	if !asked {
		t.Error("the system was not asked")
	}
}

// Windows can take half a minute to start the updater. The page does not wait for that.
func TestAStartHoldsNoPageUp(t *testing.T) {
	f := newRequests(t)
	f.starter.start = func() error {
		done := make(chan error, 1)
		go func() {
			err := f.DropExpiredRollback(context.WithoutCancel(t.Context()))
			if down := f.Down(context.WithoutCancel(t.Context()), update.Status{}); down != nil {
				err = errors.Join(err, down)
			}
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the start holds the page up")
		}
		return nil
	}
	if err := f.Ask(t.Context(), update.Request{Action: update.ActionInstall}); err != nil {
		t.Fatal(err)
	}
	f.wantWaiting(t, true)
}

// Only one of many that ask at once is saved and started.
func TestAskAtOnce(t *testing.T) {
	f := newRequests(t)
	const askers = 8
	results := make(chan error, askers)
	for range askers {
		go func() {
			results <- f.Ask(context.WithoutCancel(t.Context()), update.Request{Action: update.ActionInstall})
		}()
	}
	taken := 0
	for range askers {
		switch err := <-results; {
		case err == nil:
			taken++
		case !errors.Is(err, update.ErrRequestWaiting):
			t.Error(err)
		}
	}
	if started := f.starter.started.Load(); taken != 1 || started != 1 {
		t.Errorf("%d were taken and %d started, want one", taken, started)
	}
}

func (f requestsFixture) saveWaiting(t *testing.T, req update.Request) {
	t.Helper()
	req.Trigger, req.RequestedAt = update.TriggerRequest, time.Now().Add(-time.Hour)
	if err := update.SaveRequest(f.dir, req); err != nil {
		t.Fatal(err)
	}
}

func TestRequestsRaise(t *testing.T) {
	install := update.Request{Action: update.ActionInstall, By: "admin"}
	take := func(f requestsFixture) error {
		_, _, err := update.TakeRequest(f.dir)
		return errors.Join(err, errDown)
	}
	for name, tt := range map[string]struct {
		waiting *update.Request
		down    error
		start   func(t *testing.T, f requestsFixture) error
		started int32
		left    bool
		outcome update.Outcome
		reason  string
		event   string
	}{
		"nothing waits":  {},
		"an install":     {waiting: &install, started: 1, left: true, event: "update.requested"},
		"nothing starts": {waiting: &install, down: errDown, outcome: update.OutcomeFailed, reason: "widget-update.path is failed.", event: "update.trigger_failed"},
		"the start fails": {
			waiting: &install, started: 1,
			start:   func(*testing.T, requestsFixture) error { return errDown },
			outcome: update.OutcomeFailed, reason: "widget-update.path is failed.", event: "update.trigger_failed",
		},
		"the updater has it": {
			waiting: &install, started: 1,
			start: func(_ *testing.T, f requestsFixture) error { return take(f) },
			event: "update.start_unclear",
		},
		"a rollback": {
			waiting: &update.Request{Action: update.ActionRollback, Version: "1.0.0"},
			outcome: update.OutcomeRollbackRefused, event: "update.rollback_refused",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRequests(t)
			f.starter.down = tt.down
			if tt.start != nil {
				f.starter.start = func() error { return tt.start(t, f) }
			}
			if tt.waiting != nil {
				f.saveWaiting(t, *tt.waiting)
			}
			f.Raise(t.Context())
			f.wantWaiting(t, tt.left)
			if n := f.starter.started.Load(); n != tt.started {
				t.Errorf("started %d times, want %d", n, tt.started)
			}
			last, _, err := update.LoadStatus(f.dir)
			if err != nil || last.Outcome != tt.outcome || !strings.HasSuffix(last.Error, tt.reason) {
				t.Errorf("last attempt %+v (%v), want %q with %q", last, err, tt.outcome, tt.reason)
			}
			if tt.event != "" {
				f.wantLogged(t, tt.event)
			}
		})
	}
}

// The status must not say that an install is gone which the daily run may take.
func TestRaiseSaysThatTheRequestIsStillThere(t *testing.T) {
	f := newRequests(t)
	f.saveWaiting(t, update.Request{Action: update.ActionInstall})
	f.starter.start = func() error {
		f.blockRequest(t)
		return errDown
	}
	f.Raise(t.Context())
	if last, _, err := update.LoadStatus(f.dir); err != nil || !strings.Contains(last.Error, "may still take it") {
		t.Errorf("last attempt %+v (%v), want the request named as still there", last, err)
	}
}

func TestRequestsDropExpiredRollback(t *testing.T) {
	f := newRequests(t)
	f.saveWaiting(t, update.Request{Action: update.ActionRollback, Version: "1.0.0"})
	if err := f.DropExpiredRollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.wantWaiting(t, false)
	f.wantLogged(t, "update.rollback_refused")
	if last, _, err := update.LoadStatus(f.dir); err != nil || last.Outcome != update.OutcomeRollbackRefused {
		t.Errorf("last attempt %+v (%v), want a refused rollback", last, err)
	}
}
