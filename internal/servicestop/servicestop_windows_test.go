// SPDX-License-Identifier: BUSL-1.1

package servicestop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// scripted is a service whose states are given: after[n] has what is seen once n stops
// were sent, and its last one is seen until the next stop.
type scripted struct {
	t       *testing.T
	after   [][]svc.Status
	refusal []error // one for each stop sent; later ones are taken
	delay   time.Duration
	sent    int
	seen    int
}

func (s *scripted) Query() (svc.Status, error) {
	states := s.after[s.sent]
	s.seen++
	return states[min(s.seen, len(states))-1], nil
}

func (s *scripted) Control(svc.Cmd) (svc.Status, error) {
	if s.sent++; s.sent == len(s.after) {
		s.t.Fatalf("stop %d is one too many", s.sent)
	}
	s.seen = 0
	if s.sent <= len(s.refusal) {
		return svc.Status{}, s.refusal[s.sent-1]
	}
	return svc.Status{}, nil
}

func (s *scripted) RecoveryActions() ([]mgr.RecoveryAction, error) {
	if s.delay == 0 {
		return nil, nil
	}
	return []mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: s.delay}, {Type: mgr.NoAction}}, nil
}

func starting(process uint32) svc.Status {
	return svc.Status{State: svc.StartPending, ProcessId: process}
}
func running(process uint32) svc.Status { return svc.Status{State: svc.Running, ProcessId: process} }
func stopping(process uint32) svc.Status {
	return svc.Status{State: svc.StopPending, ProcessId: process}
}

var (
	stopped  = svc.Status{State: svc.Stopped}
	refusing = svc.Status{State: svc.Stopped, Win32ExitCode: uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR)}
	never    = svc.Status{State: svc.Stopped, Win32ExitCode: uint32(windows.ERROR_SERVICE_NEVER_STARTED)}
)

func TestNow(t *testing.T) {
	t.Parallel()
	starts, notReady := windows.ERROR_INVALID_SERVICE_CONTROL, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL
	for name, tc := range map[string]struct {
		after   [][]svc.Status
		refusal []error
		timeout time.Duration
		want    string
	}{
		"taken at once": {after: [][]svc.Status{{running(1)}, {stopping(1), stopped}}},
		"not running":   {after: [][]svc.Status{{stopped}}},
		"slow to say that it stops": {
			after: [][]svc.Status{{running(1)}, {running(1), stopping(1), stopping(1), stopped}},
		},
		"refused twice while it starts": {
			after:   [][]svc.Status{{starting(1)}, {starting(1)}, {running(1)}, {stopping(1), stopped}},
			refusal: []error{starts, notReady},
		},
		"started again between two looks": {after: [][]svc.Status{{running(1)}, {running(2)}, {stopping(2), stopped}}},
		"started again after it was seen stopping": {
			after: [][]svc.Status{{running(1)}, {stopping(1), running(2)}, {stopped}},
		},
		"started again under the same number": {
			after: [][]svc.Status{{running(1)}, {stopping(1), running(1)}, {stopped}},
		},
		"started again and not ready yet": {
			after:   [][]svc.Status{{running(1)}, {starting(2)}, {running(2)}, {stopped}},
			refusal: []error{nil, starts},
		},
		"already stopping": {after: [][]svc.Status{{stopping(1), stopping(1), stopped}}},
		"never takes it": {
			after: [][]svc.Status{{running(1)}, {running(1)}}, refusal: []error{notReady}, timeout: 100 * time.Millisecond,
			want: "did not take a stop",
		},
		"never stops": {after: [][]svc.Status{{running(1)}, {stopping(1)}}, want: "took the stop and has not stopped"},
		"access denied": {
			after: [][]svc.Status{{running(1)}, {running(1)}}, refusal: []error{windows.ERROR_ACCESS_DENIED},
			want: windows.ERROR_ACCESS_DENIED.Error(),
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if tc.timeout == 0 {
					tc.timeout = time.Minute
				}
				s := &scripted{t: t, after: tc.after, refusal: tc.refusal}
				err := Now(t.Context(), s, tc.timeout)
				if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
					t.Errorf("Now = %v, want %q", err, tc.want)
				}
				if s.sent != len(tc.after)-1 {
					t.Errorf("sent %d stops, want %d", s.sent, len(tc.after)-1)
				}
			})
		})
	}
}

// Windows restarts the service delay after it failed, whatever was done with it since.
func TestForGood(t *testing.T) {
	t.Parallel()
	const delay, timeout = 5 * time.Second, 30 * time.Second
	looks := func(n int, of svc.Status) []svc.Status {
		states := make([]svc.Status, n)
		for i := range states {
			states[i] = of
		}
		return states
	}
	for name, tc := range map[string]struct {
		after    [][]svc.Status
		age      time.Duration // of the first process
		noDelay  bool
		from, to time.Duration // how long it may take
	}{
		"has run for long": {
			after: [][]svc.Status{{running(1)}, {stopped}}, age: time.Hour, to: time.Second,
		},
		"started just after a failure": {
			after: [][]svc.Status{{running(1)}, append(looks(12, stopped), running(2)), {stopping(2), stopped}},
			age:   time.Second, from: 3*time.Second + delay, to: 4*time.Second + delay, // it comes after 3 s
		},
		"failed, and no restart comes": {
			after: [][]svc.Status{{refusing}}, from: delay, to: delay + time.Second,
		},
		"failed, and is restarted": {
			after: [][]svc.Status{append(looks(15, refusing), running(2)), {stopped}}, from: delay, to: 2*delay + time.Second,
		},
		"never started":       {after: [][]svc.Status{{never}}, to: time.Second},
		"stopped by hand":     {after: [][]svc.Status{{stopped}}, to: time.Second},
		"failed, no recovery": {after: [][]svc.Status{{refusing}}, noDelay: true, to: time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				began := time.Now()
				s := &scripted{t: t, after: tc.after, delay: delay}
				if tc.noDelay {
					s.delay = 0
				}
				restart, err := restartDelay(s)
				if err != nil {
					t.Fatal(err)
				}
				err = stopper{service: s, patience: timeout, say: func(string) {}, started: func(process uint32) (time.Time, error) {
					if process == 1 {
						return began.Add(-tc.age), nil
					}
					return time.Now(), nil
				}}.stop(t.Context(), timeout, restart)
				if took := time.Since(began); err != nil || took < tc.from || took > tc.to {
					t.Errorf("%v after %s, want none within %s to %s", err, took, tc.from, tc.to)
				}
				if s.sent != len(tc.after)-1 {
					t.Errorf("sent %d stops, want %d", s.sent, len(tc.after)-1)
				}
			})
		})
	}
	t.Run("fails at every restart", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			began, looked := time.Now(), uint32(0)
			var said []string
			s := stopper{patience: timeout, say: func(line string) { said = append(said, line) },
				started: func(uint32) (time.Time, error) { return time.Now(), nil }, service: looking(func() svc.Status {
					if looked++; looked%20 == 0 {
						return svc.Status{State: svc.StartPending, ProcessId: looked}
					}
					return refusing
				})}
			err := s.stop(t.Context(), timeout, delay)
			if !errors.Is(err, ErrMayRestart) || time.Since(began) > timeout+time.Second {
				t.Errorf("%v after %s", err, time.Since(began))
			}
			if len(said) != 1 || !strings.Contains(said[0], "Waiting up to 5 s") {
				t.Errorf("said %q", said)
			}
		})
	})
}

// The time that a stop may take says nothing about how long to wait for a restart.
func TestForGoodWithin(t *testing.T) {
	t.Parallel()
	const delay, timeout = 5 * time.Minute, 30 * time.Second
	t.Run("started by hand again and again", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Each start counts as one after which Windows can plan a restart.
			began, process, up := time.Now(), uint32(1), true
			next := began.Add(20 * time.Second)
			s := taking{look: func() svc.Status {
				if time.Now().After(next) {
					process, up, next = process+1, true, time.Now().Add(20*time.Second)
				}
				if up {
					return running(process)
				}
				return stopped
			}, stop: func() { up = false }}
			err := stopper{service: s, patience: 10 * time.Minute, say: func(string) {}, started: func(uint32) (time.Time, error) {
				return time.Now(), nil
			}}.stop(t.Context(), timeout, delay)
			if took := time.Since(began); process < 20 || !errors.Is(err, ErrMayRestart) || took < 10*time.Minute || took > 10*time.Minute+timeout {
				t.Errorf("%v after %s and %d starts", err, took, process-1)
			}
		})
	})
	for name, tc := range map[string]struct {
		patience, took time.Duration
		after          [][]svc.Status
		want           error
	}{
		// It counts as a new start, after which another can be planned.
		"the restart comes": {time.Hour, 1000*pollInterval + delay,
			[][]svc.Status{append(slices.Repeat([]svc.Status{refusing}, 1000), running(2)), {running(2), stopped}}, nil},
		"no restart comes":      {time.Hour, delay, [][]svc.Status{{refusing}}, nil},
		"longer than is waited": {time.Minute, time.Minute, [][]svc.Status{{refusing}}, ErrMayRestart},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				began := time.Now()
				s := &scripted{t: t, after: tc.after, delay: delay}
				said := ""
				err := ForGoodWithin(t.Context(), s, timeout, tc.patience, func(line string) { said = line })
				if up := min(delay+lateRestart, tc.patience); !strings.Contains(said, fmt.Sprintf("up to %d s", seconds(up))) {
					t.Errorf("said %q, want up to %d s", said, seconds(up))
				}
				if took := time.Since(began); !errors.Is(err, tc.want) || took < tc.took || took > tc.took+2*time.Second {
					t.Errorf("%v after %s, want %v after %s", err, took, tc.want, tc.took)
				}
			})
		})
	}
}

// A restart that comes soon is waited for. Before a later one the service is disabled.
func TestForUpgrade(t *testing.T) {
	t.Parallel()
	errRefused := errors.New("refused")
	for name, tc := range map[string]struct {
		after    [][]svc.Status
		delay    time.Duration
		from, to time.Duration
		refused  error
		disabled int
		said     string
	}{
		"no restart planned": {after: [][]svc.Status{{stopped}}, delay: time.Minute, to: time.Second},
		"soon":               {after: [][]svc.Status{{refusing}}, delay: 10 * time.Second, from: 10 * time.Second, to: 11 * time.Second, said: "Waiting up to 10 s"},
		"soon, and it stops": {after: [][]svc.Status{{refusing, refusing, running(2)}, {stopped}}, delay: 5 * time.Second, from: 5 * time.Second, to: 6 * time.Second, said: "Waiting up to 5 s"},
		"late":               {after: [][]svc.Status{{refusing}}, delay: time.Minute, to: time.Second, disabled: 1, said: "in up to 60 s, so it is disabled"},
		"late, but it ran":   {after: [][]svc.Status{{refusing, running(2)}, {stopped}}, delay: time.Minute, to: time.Second, disabled: 1, said: "disabled"},
		"cannot be disabled": {after: [][]svc.Status{{refusing}}, delay: time.Minute, to: time.Second, refused: errRefused, disabled: 1},
		"fails time and again": {
			after: [][]svc.Status{{refusing, running(2), refusing, running(3), refusing}}, delay: 10 * time.Second,
			to: 16 * time.Second, disabled: 1, said: "disabled",
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var (
					began    = time.Now()
					disabled int
					said     []string
					service  Service = &scripted{t: t, after: tc.after}
				)
				if name == "fails time and again" {
					// Each failure plans another restart 10 seconds later.
					looked := uint32(0)
					service = looking(func() svc.Status {
						if looked++; looked%20 == 0 && disabled == 0 {
							return svc.Status{State: svc.StartPending, ProcessId: looked}
						}
						return refusing
					})
				}
				err := stopper{
					service: service,
					started: func(uint32) (time.Time, error) { return time.Now(), nil },
					upgrade: &Upgrade{
						Disable: func() (bool, error) { disabled++; return true, tc.refused },
						Say:     func(line string) { said = append(said, line) },
					},
				}.stop(t.Context(), 30*time.Second, tc.delay)
				if took := time.Since(began); !errors.Is(err, tc.refused) || took < tc.from || took > tc.to {
					t.Errorf("%v after %s, want %v within %s to %s", err, took, tc.refused, tc.from, tc.to)
				}
				if disabled != tc.disabled {
					t.Errorf("disabled %d times, want %d", disabled, tc.disabled)
				}
				if all := strings.Join(said, "\n"); !strings.Contains(all, tc.said) || tc.said == "" && all != "" {
					t.Errorf("said %q, want %q", all, tc.said)
				}
			})
		})
	}
}

// taking is a service that stops at once.
type taking struct {
	look func() svc.Status
	stop func()
}

func (s taking) Query() (svc.Status, error)                   { return s.look(), nil }
func (s taking) Control(svc.Cmd) (svc.Status, error)          { s.stop(); return svc.Status{}, nil }
func (taking) RecoveryActions() ([]mgr.RecoveryAction, error) { return nil, nil }

// looking is a service that takes no stop.
type looking func() svc.Status

func (l looking) Query() (svc.Status, error) { return l(), nil }
func (l looking) Control(svc.Cmd) (svc.Status, error) {
	return svc.Status{}, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL
}
func (l looking) RecoveryActions() ([]mgr.RecoveryAction, error) { return nil, nil }

func TestStoppingIsCutOff(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Now(ctx, looking(func() svc.Status { return running(1) }), time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("Now = %v", err)
	}
}

func TestProcessStart(t *testing.T) {
	t.Parallel()
	started, err := processStart(windows.GetCurrentProcessId())
	if age := time.Since(started); err != nil || age < 0 || age > time.Hour {
		t.Errorf("this process is %s old, %v", age, err)
	}
}
