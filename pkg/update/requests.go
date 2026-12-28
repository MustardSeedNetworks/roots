// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/logsafe"
)

var (
	// ErrRequestWaiting refuses a request while another one waits, which it would
	// replace.
	ErrRequestWaiting = errors.New("an update request is waiting already")
	// ErrRequestKept reports a request that the updater did not start on and that
	// could not be withdrawn: its daily run may still take it.
	ErrRequestKept = errors.New("the update request could not be withdrawn")
	// ErrRequestFile reports a request file that could not be read or written.
	ErrRequestFile = errors.New("the update request file could not be read or written")

	errNothingSaved = errors.New("no update request was saved to start the updater on")
)

// Requests is a service's half of the update request: it asks for an update or a
// rollback, and leaves no request behind that nothing on this computer would take.
// The updater's daily run would take one, and a rollback then discards everything
// saved since. A service has one, for all that writes the request.
type Requests struct {
	dataDir, running string
	starter          requestStarter
	log              *slog.Logger

	// mu is held from the look for a waiting request until it is started or
	// withdrawn. Windows can take over half a minute for that, so what a page waits
	// for never waits for mu.
	mu sync.Mutex
	// saved is a request of save that start has not had yet. The file does not say
	// that: a file watch can take the request as soon as it is there.
	saved bool
	// failed is the last request that the updater did not start on, nil after a new one.
	failed atomic.Pointer[failedStart]
}

type failedStart struct {
	down *StarterError
	at   time.Time
}

// requestStarter is a [*Starter], or a stand-in for one in a product's tests. Its
// errors are a [*StarterError], and it must end by itself, as Starter does: nothing
// here limits its time.
type requestStarter interface {
	Check(ctx context.Context) error
	Start(ctx context.Context) error
}

// NewRequests returns the requests in dataDir of the service that runs as version
// running, which starter's updater takes.
func NewRequests(dataDir, running string, starter requestStarter, log *slog.Logger) *Requests {
	return &Requests{dataDir: dataDir, running: running, starter: starter, log: log}
}

// Ask leaves an administrator's request for the updater and starts it: [Requests.Save]
// and [Requests.Start] in one. Its trigger and time are set here.
func (r *Requests) Ask(ctx context.Context, req Request) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.save(ctx, req); err != nil {
		return err
	}
	return r.start(ctx)
}

// Save is the first half of [Requests.Ask], for a service that starts the updater
// only later. It returns [ErrRequestWaiting], or a [*StarterError] if the updater
// would not take the request; nothing is saved then. A file that fails is
// [ErrRequestFile].
func (r *Requests) Save(ctx context.Context, req Request) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.save(ctx, req)
}

// Start is the second half of [Requests.Ask], and follows a Save that succeeded:
// it has the updater take the saved request. If that fails the request is
// withdrawn and the cause returned, a [*StarterError]. A request that could not be
// withdrawn is [ErrRequestKept]. If the updater has it after all, the update is
// under way and Start returns nil.
func (r *Requests) Start(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.start(ctx)
}

func (r *Requests) save(ctx context.Context, req Request) error {
	switch _, waiting, err := PendingRequest(r.dataDir); {
	case err != nil:
		return fmt.Errorf("%w: %w", ErrRequestFile, err)
	case waiting:
		return ErrRequestWaiting
	}
	r.failed.Store(nil)
	// A browser that goes away must not make the answer look like a good one.
	if err := r.starter.Check(context.WithoutCancel(ctx)); err != nil {
		r.logFailure(ctx, req, err)
		return err
	}
	req.Trigger, req.RequestedAt = TriggerRequest, time.Now().UTC()
	if err := SaveRequest(r.dataDir, req); err != nil {
		return fmt.Errorf("%w: %w", ErrRequestFile, err)
	}
	r.saved = true
	return nil
}

func (r *Requests) start(ctx context.Context) error {
	if !r.saved {
		return errNothingSaved
	}
	r.saved = false
	// Nor must it stop the start halfway.
	cause := r.starter.Start(context.WithoutCancel(ctx))
	if cause == nil {
		return nil
	}
	at := time.Now()
	withdrawn, err := r.withdraw(ctx, cause)
	if err != nil || !withdrawn {
		return err
	}
	if down, ok := errors.AsType[*StarterError](cause); ok {
		r.failed.Store(&failedStart{down: down, at: at})
	}
	return cause
}

// withdraw takes back the request that the updater did not start on. withdrawn is
// false if the updater has it.
func (r *Requests) withdraw(ctx context.Context, cause error) (withdrawn bool, err error) {
	req, withdrawn, err := TakeRequest(r.dataDir)
	switch {
	case err != nil:
		// The cause is text only: it must not be taken for a request that is gone.
		err = fmt.Errorf("%w: %w (%s)", ErrRequestKept, err, cause.Error())
		r.logFailure(ctx, req, err)
	case withdrawn:
		r.logFailure(ctx, req, cause)
	default:
		r.log.WarnContext(ctx, "the start of the updater failed, but it has the request",
			"event", "update.start_unclear", "error", cause)
	}
	return withdrawn, err
}

func (r *Requests) logFailure(ctx context.Context, req Request, err error) {
	r.log.ErrorContext(ctx, "the updater does not start",
		"event", "update.trigger_failed", "user", logsafe.String(req.By), "action", string(req.Action), "error", err)
}

// Raise is what a service calls when its last run has ended: an install that waited
// for it runs now ([RaiseRequest]). Nobody waits for an answer, so all that can
// happen is logged, and an install that does not start is withdrawn and recorded as
// the last attempt.
func (r *Requests) Raise(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saved = false
	ctx = context.WithoutCancel(ctx)
	req, raised, err := RaiseRequest(r.dataDir, r.running)
	switch {
	case errors.Is(err, ErrRollbackRefused):
		r.logRefused(ctx, err)
		return
	case err != nil:
		r.log.WarnContext(ctx, "the waiting update request could not be raised again",
			"event", "update.reraise_failed", "error", err)
		return
	case !raised:
		return
	}
	r.log.InfoContext(ctx, "the waiting update request runs now",
		"event", "update.requested", "user", logsafe.String(req.By), "action", string(req.Action), "trigger", string(req.Trigger))
	cause := r.starter.Check(ctx)
	if cause == nil {
		cause = r.starter.Start(ctx)
	}
	if cause == nil {
		return
	}
	if withdrawn, takeErr := r.withdraw(ctx, cause); withdrawn || takeErr != nil {
		r.recordFailure(ctx, cause, withdrawn)
	}
}

func (r *Requests) recordFailure(ctx context.Context, cause error, withdrawn bool) {
	reason, values := "The updater does not start.", apierr.Values{}
	if down, ok := errors.AsType[*StarterError](cause); ok {
		// The error itself can hold what the system printed, which is for the log.
		reason = fmt.Sprintf("The updater does not start: %s is %s.", down.Name, down.State)
		values["name"] = down.Name
	}
	texts := []apierr.Text{textOf(textUpdaterDown, values)}
	if !withdrawn {
		reason += " The request could not be withdrawn, so the updater's daily run may still take it."
		texts = append(texts, textOf(textRequestKept, nil))
	}
	if err := SaveStatus(r.dataDir, Status{
		At: time.Now().UTC(), Outcome: OutcomeFailed, From: r.running, Error: reason, Texts: texts,
	}); err != nil {
		r.log.WarnContext(ctx, "save the failed update attempt", "event", "update.status_not_saved", "error", err)
	}
}

// Down is why the updater would not take a request now, or did not start on the
// last one; nil if it is ready. last is the last attempt ([LoadStatus]): one made
// since such a failure ends it. The system can take seconds to answer, and holds no
// request up meanwhile, nor does a request hold this up.
func (r *Requests) Down(ctx context.Context, last Status) *StarterError {
	if down, ok := errors.AsType[*StarterError](r.starter.Check(ctx)); ok {
		return down
	}
	if failed := r.failed.Load(); failed != nil && !last.At.After(failed.at) {
		return failed.down
	}
	return nil
}

// DropExpiredRollback is [DropExpiredRollback] for a service that reports on
// updates. That one was dropped is logged and no error. While a request is being
// started it does nothing: that one has not expired, and the next report looks again.
func (r *Requests) DropExpiredRollback(ctx context.Context) error {
	if !r.mu.TryLock() {
		return nil
	}
	defer r.mu.Unlock()
	err := DropExpiredRollback(r.dataDir, r.running)
	if errors.Is(err, ErrRollbackRefused) {
		r.logRefused(ctx, err)
		return nil
	}
	return err
}

func (r *Requests) logRefused(ctx context.Context, err error) {
	r.log.WarnContext(ctx, "a rollback was not started in time, and does not wait",
		"event", "update.rollback_refused", "reason", err)
}
