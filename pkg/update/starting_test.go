// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func TestAReleaseThatIsStillStartingIsWaitedFor(t *testing.T) {
	const minute = time.Minute
	for name, tc := range map[string]struct {
		busy, silentAfter time.Duration // how long it starts, and until when it says so
		crashesAt         time.Duration
		kept              bool
		within            time.Duration // the outcome is known by then
		says              string
		cause             update.Cause
	}{
		"quick":                   {busy: 0, kept: true, within: minute},
		"minutes, and it says so": {busy: 12 * minute, silentAfter: 12 * minute, kept: true, within: 13 * minute},
		"it falls silent":         {busy: 12 * minute, silentAfter: 3 * minute, within: 5 * minute, says: "could not be confirmed to run within", cause: update.CauseFailed},
		"it never says anything":  {busy: 12 * minute, within: 2 * minute, says: "could not be confirmed to run within", cause: update.CauseFailed},
		"it stops while starting": {busy: 12 * minute, silentAfter: 12 * minute, crashesAt: 2 * minute, within: 3 * minute, says: "stopped while it was starting", cause: update.CauseFailed},
		"it says so without end":  {busy: 99 * minute, silentAfter: 99 * minute, within: 32 * minute, says: "still starting: step", cause: update.CauseStartLimit},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			synctest.Test(t, func(t *testing.T) {
				var since time.Time
				f.updater.HealthTimeout = minute
				f.updater.Health = func(_ context.Context, version string) error {
					if strings.TrimPrefix(version, "v") != "0.29.0" {
						return nil
					}
					if since.IsZero() {
						since = time.Now()
					}
					up := time.Since(since)
					if tc.crashesAt > 0 && up > tc.crashesAt {
						f.method.restarts = 3
					}
					switch {
					case up >= tc.busy:
						return nil
					case up < tc.silentAfter:
						return startingAt("step", up)
					default:
						return errors.New("the service is not serving its API yet")
					}
				}
				var log bytes.Buffer
				f.updater.Log = slog.New(slog.NewTextHandler(&log, nil))
				began := time.Now()
				err := update.RunScheduled(t.Context(), f.updater)
				if took := time.Since(began); took > tc.within {
					t.Errorf("it took %s, want at most %s", took, tc.within)
				}
				if tc.kept != (err == nil) || err != nil && (!errors.Is(err, update.ErrRolledBack) || !strings.Contains(err.Error(), tc.says)) {
					t.Errorf("Run = %v, want kept %v, %q", err, tc.kept, tc.says)
				}
				wantCause(t, f, tc.cause)
				told := 0
				if tc.silentAfter > 0 {
					told = 1
				}
				if got := strings.Count(log.String(), "event=update.starting"); got != told {
					t.Errorf("the step was logged %d times, want %d", got, told)
				}
				if undone := slices.Contains(f.method.calls, "reapply v0.28.0"); undone == tc.kept {
					t.Errorf("calls %v", f.method.calls)
				}
			})
		})
	}
}

// startingAt is what a service that is at step says after up of its start.
func startingAt(step string, up time.Duration) error {
	return &update.StartingError{Starting: instance.Starting{Step: step, Beat: 1 + int64(up/(5*time.Second))}}
}

// The process lives and holds the lock, and its step does not get on.
func TestAStepThatHangsIsUndoneAfterAMinute(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	lockDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		var lock *instance.Lock
		defer func() { _ = lock.Release() }()
		health := update.ServiceHealth(lockDir, func() (string, error) { return "", errors.New("it never listens") })
		f.updater.HealthTimeout = time.Minute
		f.updater.Health = func(ctx context.Context, version string) (err error) {
			if version == "0.28.0" {
				return nil
			}
			if lock == nil {
				if lock, err = instance.Acquire(lockDir); err != nil {
					t.Fatal(err)
				}
				if err = lock.SetStarting("step 3 of 5"); err != nil {
					t.Fatal(err)
				}
			}
			return health(ctx, version)
		}
		began := time.Now()
		err := update.RunScheduled(t.Context(), f.updater)
		if !errors.Is(err, update.ErrRolledBack) || !strings.Contains(err.Error(), "step 3 of 5") {
			t.Errorf("Run = %v, want it undone, with the step", err)
		}
		wantCause(t, f, update.CauseStartSilent)
		if took := time.Since(began); took < time.Minute || took > 65*time.Second {
			t.Errorf("it took %s, want a minute", took)
		}
	})
}

// The time to come up is not rounded up to the next time the release is asked.
func TestAReleaseIsGivenUpAsSoonAsItsTimeIsOver(t *testing.T) {
	for name, answer := range map[string]error{
		"silent": errors.New("the service is not serving its API yet"), "at a step": startingAt("step", 0),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			synctest.Test(t, func(t *testing.T) {
				f.updater.HealthTimeout = 2500 * time.Millisecond
				f.updater.Health = func(_ context.Context, version string) error {
					if version == "0.28.0" {
						return nil
					}
					return answer
				}
				began := time.Now()
				if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
					t.Errorf("Run = %v, want it undone", err)
				}
				if took := time.Since(began); took != f.updater.HealthTimeout {
					t.Errorf("it took %s, want %s", took, f.updater.HealthTimeout)
				}
			})
		})
	}
}

// A release that says it is starting gets one start and one limit, however the
// cut-off update is settled.
func TestAStartIsNotWaitedForTwiceWhenAnUpdateIsSettled(t *testing.T) {
	const minute = time.Minute
	for name, tc := range map[string]struct {
		says      func(up time.Duration) error
		crashesAt time.Duration
		starts    int
		within    time.Duration
	}{
		"it never ends": {
			says:   func(up time.Duration) error { return startingAt("step", up) },
			starts: 1, within: 31 * minute,
		},
		"it hangs": {
			says:   func(time.Duration) error { return startingAt("step", 0) },
			starts: 1, within: 2 * minute,
		},
		"it stops, and then never ends": {
			says:      func(up time.Duration) error { return startingAt("step", up) },
			crashesAt: 20 * minute, starts: 2, within: 31 * minute,
		},
		"it says so now and then": {
			says: func(up time.Duration) error {
				if up%(40*time.Second) < 20*time.Second {
					return errors.New("no answer")
				}
				return startingAt("step", up)
			},
			starts: 1, within: 31 * minute,
		},
		"it stops when the time is nearly over": {
			says:      func(up time.Duration) error { return startingAt("step", up) },
			crashesAt: 29*minute + 10*time.Second, starts: 1, within: 30 * minute,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			if !cutAt(t, f.updater, func() { panic(powerCut{}) }) {
				t.Fatal("the update was not cut short")
			}
			synctest.Test(t, func(t *testing.T) {
				began := time.Now()
				f.method.calls = nil
				f.updater.Running, f.updater.HealthTimeout = "0.30.0", minute
				f.updater.Health = func(context.Context, string) error {
					if tc.crashesAt > 0 && time.Since(began) > tc.crashesAt {
						f.method.restarts = 1
					}
					return tc.says(time.Since(began))
				}
				if _, err := f.updater.Run(t.Context()); err == nil || errors.Is(err, update.ErrSuperseded) {
					t.Errorf("Run = %v, want the failure", err)
				}
				starts := 0
				for _, call := range f.method.calls {
					if call == "start" {
						starts++
					}
				}
				if starts != tc.starts {
					t.Errorf("it was started %d times (%v), want %d", starts, f.method.calls, tc.starts)
				}
				if took := time.Since(began); took > tc.within {
					t.Errorf("it took %s, want at most %s", took, tc.within)
				}
			})
		})
	}
}

// Its start is over and it does not answer: what it said before does not matter.
func TestAReleaseThatDoesNotAnswerAfterItsStartIsStartedAgain(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	if !cutAt(t, f.updater, func() { panic(powerCut{}) }) {
		t.Fatal("the update was not cut short")
	}
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		f.method.calls = nil
		f.updater.Running, f.updater.HealthTimeout = "0.30.0", time.Minute
		f.updater.Health = func(context.Context, string) error {
			switch up := time.Since(began); {
			case up < 10*time.Second:
				return startingAt("step", up)
			case up < 90*time.Second:
				return errors.New("no answer")
			}
			return nil
		}
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) {
			t.Errorf("Run = %v, want the later release kept", err)
		}
		if want := []string{"start", "stop", "start"}; !slices.Equal(f.method.calls, want) {
			t.Errorf("calls %v, want %v", f.method.calls, want)
		}
		if took := time.Since(began); took > update.StartLimit {
			t.Errorf("it took %s, want at most %s", took, update.StartLimit)
		}
	})
}

// The second process is at the same step as the first one was, and as far.
func TestARestartWhileStartingIsFoundWithoutADifference(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	synctest.Test(t, func(t *testing.T) {
		var since time.Time
		f.updater.HealthTimeout = time.Minute
		f.updater.Health = func(_ context.Context, version string) error {
			if version == "0.28.0" {
				return nil
			}
			if since.IsZero() {
				since = time.Now()
			}
			up := time.Since(since)
			if up > 20*time.Second {
				f.method.restarts = 1
			}
			if up < 40*time.Second {
				return startingAt("step", 0)
			}
			return nil
		}
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) || !strings.Contains(err.Error(), "restarted 1 times") {
			t.Errorf("Run = %v, want it undone for the restart", err)
		}
	})
}

func TestAStepIsShownWithoutEscapeCodes(t *testing.T) {
	if got := startingAt("a\x1b[31mb\nc", 0).Error(); got != "the service is still starting: a?[31mb?c" {
		t.Errorf("it reads %q", got)
	}
}

func TestTheLogOfAStartIsShortAndHasItsLastStep(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	synctest.Test(t, func(t *testing.T) {
		var since time.Time
		f.updater.HealthTimeout = time.Minute
		f.updater.Health = func(_ context.Context, version string) error {
			if version == "0.28.0" {
				return nil
			}
			if since.IsZero() {
				since = time.Now()
			}
			second := int(time.Since(since) / time.Second)
			if second > 32 {
				f.method.restarts = 3
			}
			return startingAt(fmt.Sprintf("row %d\x1b[2J", second), time.Since(since))
		}
		var log bytes.Buffer
		f.updater.Log = slog.New(slog.NewTextHandler(&log, nil))
		if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) || strings.Contains(err.Error(), "\x1b") {
			t.Errorf("Run = %q, want it undone, and no escape code", err)
		}
		var steps []string
		for line := range strings.Lines(log.String()) {
			if _, step, found := strings.Cut(line, "event=update.starting version=0.29.0 step="); found {
				steps = append(steps, strings.TrimSpace(step))
			}
		}
		want := []string{`"row 0?[2J"`, `"row 10?[2J"`, `"row 20?[2J"`, `"row 30?[2J"`, `"row 33?[2J"`}
		if !slices.Equal(steps, want) {
			t.Errorf("the log has %q, want %q", steps, want)
		}
	})
}

func TestAStartWithoutAStepIsNotLogged(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	var log bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&log, nil))
	health := f.updater.Health
	f.updater.Health = func(ctx context.Context, version string) error {
		if version == "0.29.0" {
			return &update.StartingError{}
		}
		return health(ctx, version)
	}
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want it undone", err)
	}
	if strings.Contains(log.String(), "event=update.starting") {
		t.Errorf("logged an empty step:\n%s", &log)
	}
}
