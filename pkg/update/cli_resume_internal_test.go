// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
			Method: plainInstall{fail: fail}, DataDir: dataDir, DataDirTrust: c.DataDirTrust, Running: running,
			Health: c.DaemonHealth, HealthTimeout: 20 * time.Millisecond,
		}, nil
	}
	u := &Updater{Product: c.Product, DataDir: dataDir, DataDirTrust: c.DataDirTrust}
	work, err := u.stagingDir()
	if err != nil {
		t.Fatal(err)
	}
	if err = u.markAttempt(work, attempt{From: "1.2.0", To: "1.3.0"}); err != nil {
		t.Fatal(err)
	}
	return work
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
	t.Run("with another flag", func(t *testing.T) {
		c, _, _ := testCLI(t, t.TempDir())
		if err := c.Run(t.Context(), Args{Settle: true, Scheduled: true}); err == nil {
			t.Error("--settle --scheduled was accepted")
		}
	})
}
