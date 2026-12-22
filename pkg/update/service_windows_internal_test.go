// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package update

import (
	"context"
	"slices"
	"testing"

	"golang.org/x/sys/windows/svc"
)

// fakeHandle is a service that moves to the state a control or start asks for.
type fakeHandle struct {
	state  svc.State
	stops  int
	starts int
	env    []string
	// ranWith is the environment the service last started with.
	ranWith []string
}

func (f *fakeHandle) Query() (svc.Status, error) { return svc.Status{State: f.state}, nil }

func (f *fakeHandle) Control(c svc.Cmd) (svc.Status, error) {
	if c == svc.Stop {
		f.stops++
		f.state = svc.Stopped
	}
	return svc.Status{State: f.state}, nil
}

func (f *fakeHandle) Start(...string) error {
	f.starts++
	f.ranWith = f.env
	f.state = svc.Running
	return nil
}

func controllerFor(h *fakeHandle) *scmService {
	return &scmService{name: "Product", open: func() (serviceHandle, func(), error) {
		if h == nil {
			return nil, nil, nil
		}
		return h, func() {}, nil
	},
		readEnvironment:  func() ([]string, error) { return h.env, nil },
		writeEnvironment: func(env []string) error { h.env = env; return nil },
	}
}

func TestWindowsServiceStopsAndRestartsARunningService(t *testing.T) {
	h := &fakeHandle{state: svc.Running}
	c := controllerFor(h)
	ctx := context.Background()
	if err := c.Stop(ctx); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if h.stops != 1 || h.state != svc.Stopped {
		t.Fatalf("after Stop: stops %d, state %d", h.stops, h.state)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start = %v", err)
	}
	if h.starts != 1 || h.state != svc.Running {
		t.Fatalf("after Start: starts %d, state %d", h.starts, h.state)
	}
}

func TestWindowsServiceLeavesAStoppedServiceStopped(t *testing.T) {
	h := &fakeHandle{state: svc.Stopped}
	c := controllerFor(h)
	ctx := context.Background()
	if err := c.Stop(ctx); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start = %v", err)
	}
	if h.stops != 0 || h.starts != 0 {
		t.Fatalf("a stopped service was touched: stops %d, starts %d", h.stops, h.starts)
	}
}

func TestWindowsServiceNotInstalledIsANoOp(t *testing.T) {
	c := controllerFor(nil)
	ctx := context.Background()
	if c.Installed() {
		t.Fatal("Installed = true for a missing service")
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start = %v", err)
	}
}

// A package that registers the service again drops the settings the operator
// gave it, and starts it without them.
func TestWindowsServiceKeepsItsEnvironmentAcrossAReinstall(t *testing.T) {
	want := []string{"WIDGET_ADDR=0.0.0.0:8443", "WIDGET_DATA_DIR=D:\\Widget"}
	for _, initial := range []svc.State{svc.Running, svc.Stopped} {
		h := &fakeHandle{state: initial, env: want}
		c := controllerFor(h)
		// The second pass is the previous version going back after a failure.
		for range 2 {
			if err := c.Stop(t.Context()); err != nil {
				t.Fatalf("Stop = %v", err)
			}
			h.state, h.env, h.ranWith = svc.Running, nil, nil
			if err := c.Start(t.Context()); err != nil {
				t.Fatalf("Start = %v", err)
			}
			if !slices.Equal(h.env, want) || !slices.Equal(h.ranWith, want) || h.state != svc.Running {
				t.Fatalf("environment %q, running with %q, state %d; want %q", h.env, h.ranWith, h.state, want)
			}
		}
	}
}

func TestWindowsServiceIsNotRestartedWhenItsEnvironmentWasKept(t *testing.T) {
	h := &fakeHandle{state: svc.Running, env: []string{"WIDGET_ADDR=0.0.0.0:8443"}}
	c := controllerFor(h)
	if err := c.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.state = svc.Running
	stops := h.stops
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h.stops != stops {
		t.Fatal("the service was stopped again with nothing to restore")
	}
}

// A run that was cut short left the service stopped. The process that settles
// it did not stop it, and has to start it all the same.
func TestWindowsServiceStartsWhatAnEarlierRunStopped(t *testing.T) {
	h := &fakeHandle{state: svc.Stopped}
	c := controllerFor(h)
	resumeService(windowsMethod{service: c})
	if err := c.Stop(t.Context()); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if err := c.Start(t.Context()); err != nil {
		t.Fatalf("Start = %v", err)
	}
	if h.starts != 1 || h.state != svc.Running {
		t.Fatalf("after Start: starts %d, state %d", h.starts, h.state)
	}
}
