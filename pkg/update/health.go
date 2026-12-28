// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// HealthTimeout bounds how long the new version has to come up healthy.
const HealthTimeout = 60 * time.Second

// StartLimit bounds how long it may take when it says that it is still starting,
// as with a long change to its database. A host that limits the update job itself
// has to allow twice as long: the release an undone update goes back to is waited
// for in the same way.
const StartLimit = 30 * time.Minute

var (
	// errStartLimit is a release that was still starting at StartLimit.
	errStartLimit = fmt.Errorf("it was not done with its start after %s", StartLimit)
	errNotStarted = errors.New("start the service")
	// errStartSilent is one that is still at a step and did not get on.
	errStartSilent = errors.New("it was starting and did not get on")
)

// startingLogEvery is how often the log says what a release that starts is doing.
const startingLogEvery = 10 * time.Second

const healthPoll = time.Second

// tellStarting logs what a release that starts is doing. A step that comes too
// soon after the last one is logged with now, before the release is given up.
func (u *Updater) tellStarting(ctx context.Context, version string, doing instance.Starting, now bool) {
	step := doing.String()
	if doing.Step == "" || u.told.version == version && (u.told.step == step || !now && time.Since(u.told.at) < startingLogEvery) {
		return
	}
	u.told.version, u.told.step, u.told.at = version, step, time.Now()
	u.log().InfoContext(ctx, "the release is still starting; waiting for it", "event", "update.starting",
		"version", version, "step", step)
}

// waitHealthy waits until version is healthy, and not beyond limit. A service that
// is silent for the health timeout has failed. One that says it is still starting
// is waited for as long as it gets on and has not been started again.
func (u *Updater) waitHealthy(ctx context.Context, version string, restarts int, limit time.Time) (err error) {
	timeout := cmp.Or(u.HealthTimeout, HealthTimeout)
	deadline := time.Now().Add(timeout)
	var last instance.Starting
	var answer error
	defer func() {
		if err != nil {
			u.tellStarting(ctx, version, last, true)
		}
	}()
	for {
		askCtx, cancel := context.WithDeadline(ctx, deadline)
		asked := u.Health(askCtx, version)
		cutOff := askCtx.Err() != nil
		cancel()
		if asked == nil {
			return nil
		}
		// The end of the time cuts the last question off, which says nothing about
		// the service. What it said before that does.
		if answer == nil || !cutOff {
			answer = asked
		}
		if _, _, refused := u.refusal(version); refused {
			return notRunning(version, fmt.Errorf("health check: %s does not change the data: %w", version, answer))
		}
		starting, isStarting := errors.AsType[*StartingError](answer)
		if isStarting && starting.Starting != last {
			last = starting.Starting
			deadline = time.Now().Add(timeout)
			if now, countErr := u.Method.Restarts(ctx); countErr == nil && now != restarts {
				return notRunning(version, fmt.Errorf("health check: %s stopped while it was starting (%s)", version, last))
			}
		}
		if isStarting {
			u.tellStarting(ctx, version, last, false)
		}
		select {
		case <-ctx.Done():
			return notRunning(version, fmt.Errorf("health check: %w: %w", ctx.Err(), answer))
		case <-time.After(min(healthPoll, time.Until(deadline), time.Until(limit))):
		}
		switch now := time.Now(); {
		case !now.Before(limit):
			return says(fmt.Errorf("health check of %s: %w: %w", version, errStartLimit, answer),
				textStartLimit, apierr.Values{"version": version, "minutes": int(StartLimit.Minutes())})
		case !now.Before(deadline) && isStarting:
			return notRunning(version, fmt.Errorf("health check: %s could not be confirmed to run: %w for %s (%s): %w",
				version, errStartSilent, timeout, last, answer))
		case !now.Before(deadline):
			return notRunning(version, fmt.Errorf("health check: %s could not be confirmed to run within %s: %w", version, timeout, answer))
		}
	}
}

// startHealthy starts the service, which may be running already, and waits until
// version is healthy, but not beyond limit, and the service manager has not
// restarted it.
func (u *Updater) startHealthy(ctx context.Context, version string, limit time.Time) error {
	if err := u.Method.Start(ctx); err != nil {
		return fmt.Errorf("%w: %w", errNotStarted, err)
	}
	restarts, err := u.Method.Restarts(ctx)
	if err != nil {
		return fmt.Errorf("read the service restart count: %w", err)
	}
	if err = u.waitHealthy(ctx, version, restarts, limit); err != nil {
		return err
	}
	u.answered = true
	after, err := u.Method.Restarts(ctx)
	if err != nil {
		return fmt.Errorf("read the service restart count: %w", err)
	}
	if after != restarts {
		return notRunning(version, fmt.Errorf("health check: the service restarted %d times after %s started", after-restarts, version))
	}
	return nil
}

func notRunning(version string, err error) error {
	return says(err, textNotRunning, apierr.Values{"version": version})
}
