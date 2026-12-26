// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// managed is a service that is up or down. at is called by a stop before it does anything.
type managed struct {
	plainInstall
	down, disabled bool
	starts         int
	at             func()
}

func (m *managed) Stop(context.Context) error {
	if m.at != nil {
		m.at()
	}
	m.down = true
	return nil
}

func (m *managed) Start(context.Context) error {
	m.down = false
	m.starts++
	return nil
}

func (m *managed) Down(context.Context) (bool, error) {
	if m.disabled {
		return false, disabledError("widget", "enable it")
	}
	return m.down, nil
}

// An updater that was ended with the service stopped, and with no record of what it was
// doing, had left it down until somebody noticed. The next run starts it and says so, unless
// it is another's doing by now.
func TestARepeatedRunStartsTheServiceThatAnEndedUpdaterHadStopped(t *testing.T) {
	for name, tt := range map[string]struct {
		since  func(t *testing.T, c CLI, m *managed)
		starts int
	}{
		"ended after the stop": {starts: 1},
		"ended before the stop": {since: func(_ *testing.T, _ CLI, m *managed) {
			m.down = false
		}},
		"disabled since":                    {since: func(_ *testing.T, _ CLI, m *managed) { m.disabled = true }},
		"started and stopped by hand since": {since: func(t *testing.T, c CLI, _ *managed) { useData(t, c) }},
	} {
		t.Run(name, func(t *testing.T) {
			c, u, m := stoppable(t)
			if err := c.Run(t.Context(), Args{Settle: true}); err != nil { // the first since the boot
				t.Fatal(err)
			}
			if err := u.stop(t.Context()); err != nil {
				t.Fatal(err)
			}
			if tt.since != nil {
				tt.since(t, c, m)
			}
			down := m.down
			if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
				t.Fatal(err)
			}
			if m.starts != tt.starts || m.down != (down && tt.starts == 0) {
				t.Errorf("the service was started %d times and is down: %v; want %d starts", m.starts, m.down, tt.starts)
			}
			st, found, err := LoadStatus(c.DataDir)
			if err != nil || found != (tt.starts > 0) || found && st.Error != errLeftStopped.Error() {
				t.Errorf("status = %+v, %v, %v; want it to say what was started", st, found, err)
			}
			if exists(u.stoppedNote()) {
				t.Error("the note is still there")
			}
		})
	}
}

// A start that failed is tried again by the repeated runs, not only by the first after a boot.
// One that somebody has made since is not.
func TestARepeatedRunMakesTheStartThatFailed(t *testing.T) {
	for _, since := range []bool{false, true} {
		c, u, m := stoppable(t)
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
			t.Fatal(err)
		}
		m.down = true
		if err := u.startLater(errors.New("it does not start")); err == nil {
			t.Fatal("the reason is gone")
		}
		if since {
			useData(t, c)
		}
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
			t.Fatal(err)
		}
		if m.down != since {
			t.Errorf("used since: %v; the service is down: %v", since, m.down)
		}
	}
}

// useData is a start of the product by hand, and its end.
func useData(t *testing.T, c CLI) {
	t.Helper()
	time.Sleep(20 * time.Millisecond) // the file's time can be a little behind the clock
	lock, err := instance.Acquire(c.LockDir)
	if err == nil {
		err = lock.Release()
	}
	if err != nil {
		t.Fatal(err)
	}
}

// The note is there before the service is stopped, and not for one that was down before.
func TestTheUpdaterNotesThatItStopsTheService(t *testing.T) {
	for _, down := range []bool{false, true} {
		_, u, m := stoppable(t)
		u.down = down
		noted := false
		m.at = func() { noted = exists(u.stoppedNote()) }
		if err := u.stop(t.Context()); err != nil || noted == down {
			t.Errorf("stop = %v; down before: %v, noted: %v", err, down, noted)
		}
	}
}

// A run that ends by itself leaves no note, whatever state it leaves the service in.
func TestARunThatEndsLeavesNoNoteOfItsStop(t *testing.T) {
	c, _, tries := cannotFinish(t)
	if err := c.Run(t.Context(), Args{Settle: true}); err == nil || *tries != 1 {
		t.Fatalf("Run = %v after %d tries", err, *tries)
	}
	if note := filepath.Join(filepath.Dir(c.DataDir), "."+c.Product.Name+"-updating", stoppedName); exists(note) {
		t.Error("the note is still there")
	}
}

func stoppable(t *testing.T) (CLI, *Updater, *managed) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"off"}`)
	c, _, _ := testCLI(t, dataDir)
	m := &managed{}
	c.updater = func(context.Context, string) (*Updater, error) {
		return &Updater{Product: c.Product, Method: m, DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running}, nil
	}
	u, err := lookAt(c.Product, dataDir, c.Running, c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	u.Method, u.LockDir = m, dataDir
	return c, u, m
}
