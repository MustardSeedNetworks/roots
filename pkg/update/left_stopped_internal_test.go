// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// managed is a service that is up or down. at is called by a stop before it does anything.
type managed struct {
	plainInstall
	down, disabled bool
	starts         int
	// held is one that a stop has disabled. release fails with notReleased.
	held        bool
	notReleased error
	saying      func(string)
	planned     error // what the last stop ends with
	forGood     bool  // the last stop was one that is not followed by a disabling
	at          func()
	// failing is called by a start that fails, if there is one.
	failing func()
}

var _ holder = (*managed)(nil)

func (m *managed) Stop(context.Context) error {
	if m.at != nil {
		m.at()
	}
	m.down = true
	return nil
}

func (m *managed) Start(context.Context) error {
	if m.failing != nil {
		m.failing()
		return errors.New("it does not start")
	}
	m.down, m.held = false, false
	m.starts++
	return nil
}

func (m *managed) heldOff() (bool, error) { return m.held, nil }

func (m *managed) release(context.Context) error {
	if m.notReleased == nil {
		m.held = false
	}
	return m.notReleased
}

func (m *managed) stopForGood(context.Context) error {
	m.down, m.forGood = true, true
	if m.saying != nil {
		m.saying("Waiting up to 300 s")
	}
	return m.planned
}

func (*managed) tidy() error { return nil }

func (m *managed) say(say func(string)) func(string) {
	before := m.saying
	m.saying = say
	return before
}

func (m *managed) Down(context.Context) (bool, error) {
	if m.disabled {
		return false, disabledError("widget", "enable it")
	}
	return m.down && !m.held, nil // one that is held should run
}

// An updater that was ended with the service stopped, and with no record of what it was
// doing, had left it down until somebody noticed. The next run starts it and says so, unless
// it is another's doing by now.
func TestARepeatedRunStartsTheServiceThatAnEndedUpdaterHadStopped(t *testing.T) {
	for name, tt := range map[string]struct {
		during bool // the service writes to its lock until it is down
		since  func(t *testing.T, c CLI, m *managed)
		starts int
	}{
		"ended after the stop":              {starts: 1},
		"ended after a stop that took time": {during: true, starts: 1},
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
			if tt.during {
				m.at = func() { useData(t, c) }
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

// What the updater has stopped itself has to run again after an update or a rollback. A
// rollback leaves the note only, and an update without room for the note its folder.
func TestWhoHasStoppedTheService(t *testing.T) {
	for name, tt := range map[string]struct {
		before func(t *testing.T, c CLI, u *Updater, m *managed)
		want   bool
	}{
		"it runs": {before: func(*testing.T, CLI, *Updater, *managed) {}},
		"an administrator": {before: func(_ *testing.T, _ CLI, _ *Updater, m *managed) {
			m.down = true
		}, want: true},
		"an earlier run": {before: func(t *testing.T, _ CLI, u *Updater, _ *managed) {
			if err := u.stop(t.Context()); err != nil {
				t.Fatal(err)
			}
		}},
		"an earlier run, and then somebody else": {before: func(t *testing.T, c CLI, u *Updater, _ *managed) {
			if err := u.stop(t.Context()); err != nil {
				t.Fatal(err)
			}
			useData(t, c)
		}, want: true},
		"an earlier run, and the data were used just then": {before: func(t *testing.T, c CLI, u *Updater, _ *managed) {
			if err := u.stop(t.Context()); err != nil {
				t.Fatal(err)
			}
			useData(t, c)
			used, err := u.lastHeld()
			if err == nil {
				err = writePrivate(u.stoppedNote(), stoppedNote{Began: used, At: used})
			}
			if err != nil {
				t.Fatal(err)
			}
		}},
		"a note that cannot be read": {before: func(t *testing.T, _ CLI, u *Updater, _ *managed) {
			if err := u.stop(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(u.stoppedNote(), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: true},
		"an earlier update, and then somebody else": {before: func(t *testing.T, c CLI, u *Updater, m *managed) {
			m.down = true
			work, err := u.stagingDir(attempt{From: "1.2.0", To: "9.9.9"})
			if err == nil {
				err = markDisposable(work, attempt{From: "1.2.0", To: "9.9.9", Restart: true})
			}
			if err != nil {
				t.Fatal(err)
			}
			useData(t, c)
		}, want: true},
		"an earlier update without the note": {before: func(t *testing.T, _ CLI, u *Updater, m *managed) {
			m.down = true
			work, err := u.stagingDir(attempt{From: "1.2.0", To: "9.9.9"})
			if err == nil {
				err = markDisposable(work, attempt{From: "1.2.0", To: "9.9.9", Restart: true})
			}
			if err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			c, u, m := stoppable(t)
			tt.before(t, c, u, m)
			if got, err := u.downOnPurpose(t.Context()); err != nil || got != tt.want {
				t.Errorf("stopped on purpose: %t, %v; want %t", got, err, tt.want)
			}
		})
	}
}

// A stop can have disabled the service. Whatever takes the note away has to undo that:
// nothing looks at the service again afterwards.
func TestAServiceIsNotLeftDisabledWithoutANote(t *testing.T) {
	for name, tt := range map[string]struct {
		since  func(t *testing.T, c CLI, u *Updater, m *managed)
		starts int
		stays  bool // the note, and the disabling
	}{
		"nothing else happened": {since: func(*testing.T, CLI, *Updater, *managed) {}, starts: 1},
		"used by hand since":    {since: func(t *testing.T, c CLI, _ *Updater, _ *managed) { useData(t, c) }},
		"the note is damaged": {since: func(t *testing.T, _ CLI, u *Updater, _ *managed) {
			if err := os.WriteFile(u.stoppedNote(), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		"used by hand since, and it cannot be undone": {since: func(t *testing.T, c CLI, _ *Updater, m *managed) {
			useData(t, c)
			m.notReleased = errors.New("access denied")
		}, stays: true},
	} {
		t.Run(name, func(t *testing.T) {
			c, u, m := stoppable(t)
			if err := u.stop(t.Context()); err != nil {
				t.Fatal(err)
			}
			m.held = true
			tt.since(t, c, u, m)
			_, _ = u.startLeftStopped(t.Context())
			if m.starts != tt.starts || m.held != tt.stays || exists(u.stoppedNote()) != tt.stays {
				t.Errorf("%d starts, disabled: %v, note: %v; want %d, %v, %v",
					m.starts, m.held, exists(u.stoppedNote()), tt.starts, tt.stays, tt.stays)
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

// A service that takes its lock and then does not start has not been used by anybody else, so
// the run after that tries again. It does whatever says that the service is to be started.
func TestAStartThatFailedAgainIsTriedAgain(t *testing.T) {
	for name, leave := range map[string]func(*Updater) error{
		"the note": func(u *Updater) error { return u.stop(t.Context()) },
		"the mark of an update": func(u *Updater) error {
			_, err := u.stagingDir(attempt{Restart: true})
			return err
		},
		"an update that ended early": func(u *Updater) error {
			work, err := u.stagingDir(attempt{Restart: true})
			if err == nil && u.abandon(t.Context(), work) == nil {
				err = errors.New("the start did not fail")
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, u, m := stoppable(t)
			if err := c.Run(t.Context(), Args{Settle: true}); err != nil {
				t.Fatal(err)
			}
			m.failing = func() { useData(t, c) }
			if err := leave(u); err != nil {
				t.Fatal(err)
			}
			m.down = true
			_ = c.Run(t.Context(), Args{Settle: true})
			if !m.down {
				t.Fatal("the start did not fail")
			}
			m.failing = nil
			if err := c.Run(t.Context(), Args{Settle: true}); err != nil || m.down {
				t.Errorf("Run = %v, and the service is down: %v", err, m.down)
			}
		})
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

// Only the last stop of a run may wait for as long as Windows can still start the service.
func TestAnUndoingStopsForGoodWhatWasDown(t *testing.T) {
	for _, down := range []bool{false, true} {
		_, u, m := stoppable(t)
		u.down, m.down = down, false
		if err := SaveStatus(u.DataDir, Status{At: time.Now().UTC(), Outcome: OutcomeUnsettled, From: "1.2.0", To: "1.1.0"}); err != nil {
			t.Fatal(err)
		}
		if err := u.stopAgain(t.Context(), slog.New(slog.DiscardHandler)); err != nil || m.saying != nil {
			t.Errorf("stopAgain = %v, and later stops are told to it: %v", err, m.saying != nil)
		}
		if m.down != down || m.forGood != down {
			t.Errorf("down before: %v; now: %v, for good: %v", down, m.down, m.forGood)
		}
		st, _, err := LoadStatus(u.DataDir)
		if why, waits := st.Waiting(); err != nil || waits != down || down && !strings.HasSuffix(why, "Waiting up to 300 s. To run the service, start it after that") {
			t.Errorf("down before: %v; the status says %q, %v", down, why, err)
		}
		if got := codesOf(st.Texts); down && (got != "start_later" || !strings.HasSuffix(st.Detail, "Waiting up to 300 s")) {
			t.Errorf("the status says %q by code, and %q", got, st.Detail)
		}
	}
}

// The wait for a restart is over when the run is, whatever came of it.
func TestTheStatusOfAnUndoingDoesNotStayOnTheWait(t *testing.T) {
	for planned, code := range map[error]string{nil: "", errMayStart: "may_start ", errors.New("access denied"): "not_stopped "} {
		c, _, m := stoppable(t)
		m.down, m.planned, m.fail = true, planned, errors.New(strings.Repeat("the package is refused. ", 100))
		build := c.updater
		c.updater = func(ctx context.Context, source string) (*Updater, error) {
			u, err := build(ctx, source)
			u.Source, u.Verifier, u.Health = latestSource{tag: "v1.3.0"}, plainInstall{}, c.DaemonHealth
			return u, err
		}
		err := c.Run(t.Context(), Args{})
		st, _, loadErr := LoadStatus(c.DataDir)
		if why, waits := st.Waiting(); !errors.Is(err, ErrRolledBack) || loadErr != nil || !m.forGood || waits || st.Outcome != OutcomeRolledBack ||
			planned != nil && !strings.Contains(st.Error, planned.Error()) {
			t.Errorf("Run = %v; stopped for good: %v; the status is %+v, %q, %v", err, m.forGood, st, why, loadErr)
		}
		if got := codesOf(st.Texts); !strings.HasPrefix(got, code+"package") {
			t.Errorf("the status says %q by code, want %q first", got, code)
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

// Another program can be installing the product by hand just then. The next run is made of what
// is installed by that time.
func TestALeftServiceIsNotStartedWithAnotherProgram(t *testing.T) {
	_, u, m := stoppable(t)
	if err := u.stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	own, installed := filepath.Join(dir, "own"), filepath.Join(dir, "installed")
	if err := errors.Join(os.WriteFile(own, nil, 0o600), os.WriteFile(installed, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	u.ownProgram, u.installedProgram = own, installed
	if started, err := u.startLeftStopped(t.Context()); err != nil || started || m.starts > 0 || !exists(u.stoppedNote()) {
		t.Errorf("started %v, %v; the note is there: %v", started, err, exists(u.stoppedNote()))
	}
	u.ownProgram = installed
	if started, err := u.startLeftStopped(t.Context()); err != nil || !started {
		t.Errorf("the next run started %v, %v", started, err)
	}
}

// The service that cannot be started while packages change is said to be down.
func TestAWaitingRunSaysThatTheServiceCouldNotBeStarted(t *testing.T) {
	_, u, m := stoppable(t)
	m.failing = func() {}
	if err := u.packagesWait(t.Context(), errPackagesBusy, true, false); err == nil || !strings.Contains(err.Error(), "The service is down") {
		t.Errorf("it says %v", err)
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

// An updater is used for one run after another by a product that keeps it.
func TestARunForgetsThatTheDataWereOpenInAnEarlierOne(t *testing.T) {
	_, u, _ := stoppable(t)
	u.open, u.Source = true, latestSource{err: errors.New("no network")}
	if _, err := u.Run(t.Context()); u.open {
		t.Errorf("Run = %v, and the data still count as open", err)
	}
}

// The time that the system gives the lock file and the clock of the note are compared, so a
// process that has the data right after the note must be the later one.
func TestTheDataCountAsUsedByAnotherProcessRightAfterTheNote(t *testing.T) {
	const takes = "UPDATE_TEST_TAKE_LOCK"
	if dir := os.Getenv(takes); dir != "" {
		lock, err := instance.Acquire(dir)
		if err == nil {
			err = lock.Release()
		}
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	_, u, _ := stoppable(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err = u.stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		note, readErr := u.readStopNote()
		child := exec.CommandContext(t.Context(), exe, "-test.run=^"+t.Name()+"$")
		child.Env = append(os.Environ(), takes+"="+u.LockDir)
		out, runErr := child.CombinedOutput()
		used, heldErr := u.lastHeld()
		if err = errors.Join(readErr, runErr, heldErr); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if t.Logf("noted at %v, used %v later", note.At, used.Sub(note.At)); !used.After(note.At) {
			t.Error("the use looks earlier than the note")
		}
	}
}

// Two runs in one boot must agree on it. On Windows this makes the volatile key.
func TestABootHasOneName(t *testing.T) {
	first, err := bootID()
	second, againErr := bootID()
	if err = errors.Join(err, againErr); err != nil || first == "" || first != second {
		t.Errorf("the boot is %q and then %q, %v", first, second, err)
	}
	t.Logf("this boot is %s", first)
}
