// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/release"
)

// The timer settles an update that was cut short even while updates are off:
// the service may not start until it has.
func TestCLIScheduledSettlesACutShortUpdateWhateverTheMode(t *testing.T) {
	for _, mode := range []string{"off", "check", "automatic"} {
		t.Run(mode, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"`+mode+`"}`)
			c, _, _ := testCLI(t, dataDir)
			work := cutOff(t, &c, dataDir, "1.3.0", nil)
			err := c.Run(t.Context(), Args{Scheduled: true})
			if err != nil {
				t.Fatalf("Run = %v", err)
			}
			if _, err = os.Lstat(filepath.Join(work, attemptName)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the attempt is still open: %v", err)
			}
		})
	}
}

// cutOff leaves dataDir as an update from 1.2.0 to 1.3.0 that lost power did,
// with running installed, and gives c an updater without a network whose package
// manager answers with fail.
func cutOff(t *testing.T, c *CLI, dataDir, running string, fail error) string {
	t.Helper()
	c.updater = func(context.Context, string) (*Updater, error) {
		return &Updater{
			Product: c.Product, Verifier: plainInstall{}, Source: latestSource{err: errors.New("no network")},
			Method: plainInstall{fail: fail}, DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: running,
			Health: c.DaemonHealth, HealthTimeout: 20 * time.Millisecond,
			askInstalled: func() (string, error) { return running, nil },
		}, nil
	}
	u, err := lookAt(c.Product, dataDir, "", c.DataDirTrust)
	if err != nil {
		t.Fatal(err)
	}
	work, err := u.stagingDir(attempt{From: "1.2.0", To: "1.3.0"})
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(u.markAttempt(work, attempt{From: "1.2.0", To: "1.3.0"}), markInstalling(work)); err != nil {
		t.Fatal(err)
	}
	return work
}

// What was cut off is finished also when the saved settings or the waiting request cannot be
// read: both are no business of it, and the service may be stopped.
func TestCLIFinishesACutOffUpdateWhateverCannotBeRead(t *testing.T) {
	for _, name := range []string{SettingsName, RequestName} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"off"}`)
			c, _, _ := testCLI(t, dataDir)
			cutOff(t, &c, dataDir, "1.3.0", nil)
			if err := os.WriteFile(filepath.Join(dataDir, name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			err := c.Run(t.Context(), Args{})
			if c.unfinished() {
				t.Fatalf("Run = %v, and the update is still open", err)
			}
			if (err != nil) != (name == SettingsName) {
				t.Errorf("Run = %v; only settings that cannot be used are the administrator's to put right", err)
			}
		})
	}
}

// Without its record a run that was cut off cannot be finished. The service runs again, once,
// and the reason is in the answer. After that the next run is an ordinary one.
func TestCLIStartsTheServiceOfARunWithoutItsRecord(t *testing.T) {
	for _, args := range []Args{{Settle: true}, {Scheduled: true}} {
		for _, damage := range []string{"", "{", "missing"} {
			t.Run(fmt.Sprintf("%+v %q", args, damage), func(t *testing.T) {
				dataDir := filepath.Join(t.TempDir(), "data")
				writeSettingsFile(t, dataDir, `{"mode":"off"}`)
				c, _, _ := testCLI(t, dataDir)
				record := filepath.Join(cutOff(t, &c, dataDir, "1.3.0", nil), attemptName)
				err := os.WriteFile(record, []byte(damage), 0o600)
				if damage == "missing" {
					err = errors.Join(os.Remove(record), os.WriteFile(filepath.Join(filepath.Dir(record), stateName), nil, 0o600))
				}
				if err != nil {
					t.Fatal(err)
				}
				starts, build := 0, c.updater
				c.DaemonHealth = func(context.Context, string) error {
					if starts == 0 {
						return errors.New("it is down")
					}
					return nil
				}
				c.updater = func(ctx context.Context, source string) (*Updater, error) {
					u, buildErr := build(ctx, source)
					u.Method, u.Health = countedStarts{plainInstall{}, &starts}, c.DaemonHealth
					return u, buildErr
				}
				if err = c.Run(t.Context(), args); !errors.Is(err, errRecordLost) || starts != 1 {
					t.Errorf("Run = %v after %d starts, want the reason after one", err, starts)
				}
				if err = c.Run(t.Context(), args); errors.Is(err, errRecordLost) || starts != 1 {
					t.Errorf("a second Run = %v after %d starts, want an ordinary run", err, starts)
				}
				followsTheStatus(t, c, dataDir, filepath.Dir(record))
			})
		}
	}
}

type countedStarts struct {
	plainInstall
	starts *int
}

func (m countedStarts) Start(ctx context.Context) error {
	*m.starts++
	return m.plainInstall.Start(ctx)
}

func TestCLISettle(t *testing.T) {
	t.Run("nothing to finish", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"automatic"}`)
		c, out, _ := testCLI(t, dataDir)
		c.updater = func(context.Context, string) (*Updater, error) {
			t.Error("an updater was built")
			return nil, errors.New("not wanted")
		}
		if err := SaveRequest(dataDir, Request{Action: ActionInstall, Trigger: TriggerRequest}); err != nil {
			t.Fatal(err)
		}
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil || out.Len() != 0 {
			t.Errorf("Run = %v, output %q; want neither", err, out)
		}
		if _, waiting, err := PendingRequest(dataDir); err != nil || !waiting {
			t.Errorf("the waiting request is gone: %v", err)
		}
	})
	t.Run("finishes it", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, _, _ := testCLI(t, dataDir)
		cutOff(t, &c, dataDir, "1.3.0", nil)
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil || c.unfinished() {
			t.Errorf("Run = %v, still unfinished: %v", err, c.unfinished())
		}
	})
	t.Run("undoes it", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, out, logged := testCLI(t, dataDir)
		cutOff(t, &c, dataDir, "1.2.0", nil)
		if err := c.Run(t.Context(), Args{Settle: true}); err != nil || c.unfinished() {
			t.Errorf("Run = %v, still unfinished: %v; the host is whole, so want success", err, c.unfinished())
		}
		if !strings.Contains(out.String(), "cut short") || !strings.Contains(logged.String(), "update.settled") {
			t.Errorf("output %q, log %q; want both to say what happened", out, logged)
		}
	})
	t.Run("under a later release", func(t *testing.T) {
		for _, args := range []Args{{Settle: true}, {Scheduled: true}, {}} {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"off"}`)
			c, out, _ := testCLI(t, dataDir)
			cutOff(t, &c, dataDir, "1.4.0", errors.New("nothing may be installed"))
			if err := c.Run(t.Context(), args); err != nil || c.unfinished() {
				t.Errorf("%+v: Run = %v, still unfinished: %v; want success", args, err, c.unfinished())
			}
			if !strings.Contains(out.String(), "1.4.0") {
				t.Errorf("%+v: output %q does not name the release that stays", args, out)
			}
		}
	})
	t.Run("under a later release, and cannot be cleared away", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs a directory its owner may not write to")
		}
		for _, args := range []Args{{Settle: true}, {Scheduled: true}, {}} {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"off"}`)
			c, _, _ := testCLI(t, dataDir)
			var work string
			// The last thing before it is cleared away is the health check.
			c.DaemonHealth = func(context.Context, string) error { return chmod(work, 0o500) }
			work = cutOff(t, &c, dataDir, "1.4.0", errors.New("nothing may be installed"))
			err := c.Run(t.Context(), args)
			if chmodErr := chmod(work, 0o700); chmodErr != nil {
				t.Fatal(chmodErr)
			}
			if err == nil || errors.Is(err, ErrSuperseded) || !strings.Contains(err.Error(), "1.4.0") || !c.unfinished() {
				t.Errorf("%+v: Run = %v, still unfinished: %v; want the failure", args, err, c.unfinished())
			}
		}
	})
	t.Run("cannot finish it", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, _, _ := testCLI(t, dataDir)
		broken := errors.New("the package manager is broken")
		cutOff(t, &c, dataDir, "1.3.0", broken)
		if err := c.Run(t.Context(), Args{Settle: true}); !errors.Is(err, broken) || !c.unfinished() {
			t.Errorf("Run = %v, still unfinished: %v; want the failure", err, c.unfinished())
		}
	})
	t.Run("an update is under way", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, out, _ := testCLI(t, dataDir)
		cutOff(t, &c, dataDir, "1.3.0", nil)
		release, err := NewRunGuard(dataDir).Acquire()
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if err = c.Run(t.Context(), Args{Settle: true}); err != nil || out.Len() != 0 {
			t.Errorf("Run = %v, output %q; want neither", err, out)
		}
	})
	t.Run("by hand while another run finishes it", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, _, _ := testCLI(t, dataDir)
		cutOff(t, &c, dataDir, "1.3.0", nil)
		release, err := runningIn(t, c)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if err = c.Run(t.Context(), Args{}); !errors.Is(err, ErrUpdateRunning) {
			t.Errorf("Run = %v, want ErrUpdateRunning", err)
		}
		wantOutcome(t, dataDir, OutcomeUnsettled) // the other run's to replace
	})
	// One left behind would undo the update that is just being made.
	for name, args := range map[string]Args{"scheduled": {Scheduled: true}, "by hand": {}} {
		t.Run("a rollback asked for during another run, "+name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"off"}`)
			c, _, _ := testCLI(t, dataDir)
			c.updater = func(context.Context, string) (*Updater, error) {
				return &Updater{Product: c.Product, DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running}, nil
			}
			release, err := runningIn(t, c)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if err = SaveRequest(dataDir, Request{
				Action: ActionRollback, Trigger: TriggerRequest, RequestedAt: time.Now(), By: "admin", Version: "1.1.0",
			}); err != nil {
				t.Fatal(err)
			}
			if err = c.Run(t.Context(), args); (err != nil) != (name == "by hand") {
				t.Errorf("Run = %v", err)
			}
			if _, found, err := PendingRequest(dataDir); found || err != nil {
				t.Errorf("the rollback still waits (%v)", err)
			}
			wantOutcome(t, dataDir, OutcomeRollbackRefused)
		})
	}
	t.Run("with another flag", func(t *testing.T) {
		c, _, _ := testCLI(t, t.TempDir())
		if err := c.Run(t.Context(), Args{Settle: true, Scheduled: true}); err == nil {
			t.Error("--settle --scheduled was accepted")
		}
	})
}

// The question a package script asks before a removal. It leaves everything as
// it is, whatever the answer.
func TestCLIUnfinished(t *testing.T) {
	ask := func(t *testing.T, c CLI) error {
		t.Helper()
		before := listing(t, filepath.Dir(c.DataDir))
		err := c.Run(t.Context(), Args{Unfinished: true})
		if after := listing(t, filepath.Dir(c.DataDir)); after != before {
			t.Errorf("it changed the host:\n%s\nis now\n%s", before, after)
		}
		return err
	}
	t.Run("before there is any data", func(t *testing.T) {
		c, out, _ := testCLI(t, filepath.Join(t.TempDir(), "data"))
		if err := ask(t, c); err != nil || out.Len() != 0 {
			t.Errorf("Run = %v, output %q; want neither", err, out)
		}
	})
	t.Run("only a mark in the data", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		if err := os.WriteFile(filepath.Join(dataDir, MixedName), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		c, _, _ := testCLI(t, dataDir)
		if err := ask(t, c); err != nil {
			t.Errorf("Run = %v: what the service can write blocks a removal", err)
		}
	})
	t.Run("a cut-off update", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, _, _ := testCLI(t, dataDir)
		work := cutOff(t, &c, dataDir, "1.3.0", nil)
		release, err := NewRunGuard(dataDir).Acquire() // it asks for no lock
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		err = ask(t, c)
		if !errors.Is(err, ErrUnfinished) {
			t.Fatalf("Run = %v, want ErrUnfinished", err)
		}
		for _, want := range []string{c.Product.runUpdate(), "Its folder is " + work, removeCommand(work)} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%q lacks %q", err, want)
			}
		}
	})
	t.Run("while one downloads", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, _, _ := testCLI(t, dataDir)
		asked := false
		u := &Updater{
			Product: c.Product, DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: "1.2.0", Method: plainInstall{},
			Source: latestSource{tag: "v1.3.0"}, Verifier: fetching(func() error {
				asked = true
				if err := ask(t, c); !errors.Is(err, ErrUnfinished) || !strings.Contains(err.Error(), "an update is running") {
					t.Errorf("Run = %v, want it to say that an update is running", err)
				}
				return errors.New("the download failed")
			}),
		}
		if _, err := u.Run(t.Context()); err == nil || !asked {
			t.Fatalf("Run = %v, asked: %v", err, asked)
		}
		if err := ask(t, c); err != nil {
			t.Errorf("once it has ended: %v, want nil", err)
		}
	})
	t.Run("after an updater that died while it downloaded", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, _, _ := testCLI(t, dataDir)
		release, err := runningIn(t, c)
		if err != nil {
			t.Fatal(err)
		}
		release() // as the system does for a process that dies
		u, err := lookAt(c.Product, dataDir, "", c.DataDirTrust)
		if err == nil {
			_, err = u.stagingDir(attempt{From: "1.2.0", To: "1.3.0"})
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = ask(t, c); err != nil {
			t.Errorf("Run = %v: what a dead updater left blocks a removal", err)
		}
	})
	t.Run("while the service holds the run lock", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writeSettingsFile(t, dataDir, `{"mode":"off"}`)
		c, _, _ := testCLI(t, dataDir)
		release, err := NewRunGuard(dataDir).Acquire()
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if err = ask(t, c); err != nil {
			t.Errorf("Run = %v: a test run blocks a removal", err)
		}
	})
	t.Run("without the rights", func(t *testing.T) {
		c, _, _ := testCLI(t, filepath.Join(t.TempDir(), "data"))
		c.privileged = func() bool { return false }
		if err := ask(t, c); !errors.Is(err, ErrNotPrivileged) || errors.Is(err, ErrUnfinished) {
			t.Errorf("Run = %v, want ErrNotPrivileged", err)
		}
	})
	t.Run("with another flag", func(t *testing.T) {
		c, _, _ := testCLI(t, filepath.Join(t.TempDir(), "data"))
		if err := c.Run(t.Context(), Args{Unfinished: true, Settle: true}); err == nil || errors.Is(err, ErrUnfinished) {
			t.Errorf("Run = %v, want a refusal of the flags", err)
		}
	})
}

// fetching is a release that calls the function while it downloads.
type fetching func() error

func (fetching) Verify(string, string, string) error { return nil }

func (f fetching) Fetch(context.Context, release.Source, string, string, string) (string, error) {
	return "", f()
}

// runningIn is a run of c's update that is under way until release is called.
func runningIn(t *testing.T, c CLI) (release func(), err error) {
	t.Helper()
	u, err := lookAt(c.Product, c.DataDir, "", c.DataDirTrust)
	if err != nil {
		return nil, err
	}
	return u.holdRunning()
}

// listing names every file under dir with its size and time.
func listing(t *testing.T, dir string) string {
	t.Helper()
	var lines strings.Builder
	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path) // a listing on Windows has old times of directories
		if err == nil {
			_, _ = fmt.Fprintln(&lines, path, info.Size(), info.Mode(), info.ModTime())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return lines.String()
}

func chmod(path string, perm fs.FileMode) error { return os.Chmod(path, perm) }

// followsTheStatus does what the status says about folder, and wants nothing left to say.
func followsTheStatus(t *testing.T, c CLI, dataDir, folder string) {
	t.Helper()
	st, _, err := LoadStatus(dataDir)
	if err != nil || !strings.HasSuffix(st.Error, removeCommand(folder)) {
		t.Errorf("status = %+v, %v; want the command that ends it", st, err)
	}
	if err = os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
		t.Errorf("Run = %v once the folder is gone", err)
	}
	if st, _, err = LoadStatus(dataDir); err != nil || strings.Contains(st.Error, folder) {
		t.Errorf("status = %+v, %v; the folder is gone", st, err)
	}
}

// Where the data may be of two versions the service stays down, and the status says how to
// go on until somebody has moved the folder.
func TestCLIStatusWhileTheServiceStaysDown(t *testing.T) {
	for _, damage := range []string{"", "missing"} {
		t.Run(damage, func(t *testing.T) {
			temp := t.TempDir()
			// So long that not all of the text fits.
			dataDir := filepath.Join(temp, strings.Repeat("n", max(1, 200-len(temp)-len("//data"))), "data")
			writeSettingsFile(t, dataDir, `{"mode":"off"}`)
			c, _, _ := testCLI(t, dataDir)
			folder := cutOff(t, &c, dataDir, "1.3.0", nil)
			record := filepath.Join(folder, attemptName)
			err := errors.Join(os.WriteFile(record, nil, 0o600), os.WriteFile(filepath.Join(dataDir, MixedName), nil, 0o600),
				os.WriteFile(filepath.Join(folder, stateName), nil, 0o600))
			if damage == "missing" {
				err = errors.Join(err, os.Remove(record))
			}
			if err != nil {
				t.Fatal(err)
			}
			c.DaemonHealth = func(context.Context, string) error { return errors.New("it is down") }
			build := c.updater
			c.updater = func(ctx context.Context, source string) (*Updater, error) {
				u, buildErr := build(ctx, source)
				u.Health = c.DaemonHealth
				return u, buildErr
			}
			step := "then move the update's folder elsewhere, " + c.Product.runUpdate() + ", and start the service"
			for range 2 {
				if err = c.Run(t.Context(), Args{Scheduled: true}); !errors.Is(err, errRecordLost) {
					t.Errorf("Run = %v", err)
				}
				st, _, loadErr := LoadStatus(dataDir)
				if loadErr != nil || !strings.Contains(st.Error, step) || !strings.Contains(st.Error, folder+"\nThe data folder: "+dataDir+"\n") ||
					strings.Contains(st.Error, removeCommand(folder)) {
					t.Errorf("status = %+v, %v; want the way out, and not to delete the folder", st, loadErr)
				}
			}
			if err = errors.Join(os.Remove(filepath.Join(dataDir, MixedName)), os.Rename(folder, filepath.Join(t.TempDir(), "elsewhere"))); err != nil {
				t.Fatal(err)
			}
			if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Errorf("Run = %v once the folder is gone", err)
			}
			if st, found, loadErr := LoadStatus(dataDir); loadErr != nil || found {
				t.Errorf("status = %+v, %v; want none", st, loadErr)
			}
		})
	}
}
