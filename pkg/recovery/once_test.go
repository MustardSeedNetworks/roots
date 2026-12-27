// SPDX-License-Identifier: BUSL-1.1

package recovery

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
	"time"
)

// keepTrigger makes the trigger one that cannot be removed. On macOS and Windows the
// token beside it could still be written. On Linux only root can arrange that, so
// there the whole directory is closed to writing.
func keepTrigger(t *testing.T, trigger string) (release func()) {
	t.Helper()
	dir := filepath.Dir(trigger)
	run := func(cmd *exec.Cmd) {
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%q: %v: %s", cmd.Args, err, out)
		}
	}
	switch runtime.GOOS {
	case "windows":
		// Denies everyone, administrators too.
		run(exec.CommandContext(t.Context(), "icacls", trigger, "/deny", "*S-1-1-0:(DE)"))
		run(exec.CommandContext(t.Context(), "icacls", dir, "/deny", "*S-1-1-0:(DC)"))
		release = func() {
			run(exec.CommandContext(t.Context(), "icacls", dir, "/remove:d", "*S-1-1-0"))
			run(exec.CommandContext(t.Context(), "icacls", trigger, "/remove:d", "*S-1-1-0"))
		}
	case "darwin":
		run(exec.CommandContext(t.Context(), "chflags", "uchg", trigger))
		release = func() { run(exec.CommandContext(t.Context(), "chflags", "nouchg", trigger)) }
	default:
		if os.Geteuid() == 0 {
			t.Skip("a mode does not stop root")
		}
		run(exec.CommandContext(t.Context(), "chmod", "500", dir))
		release = func() { run(exec.CommandContext(t.Context(), "chmod", "700", dir)) }
	}
	return release
}

func TestATriggerThatStaysGivesNoToken(t *testing.T) {
	t.Parallel()
	m := newManager(t, DefaultTTL)
	touch(t, m.TriggerPath())
	release := keepTrigger(t, m.TriggerPath())
	for range 2 {
		_, issued, err := m.Poll()
		if issued || !errors.Is(err, fs.ErrPermission) {
			t.Errorf("Poll = %v, %v; want no token and why", issued, err)
		}
		if _, live := m.Outstanding(); live {
			t.Error("a token is live although its trigger is still there")
		}
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(m.TriggerPath()), TokenName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a token was written: %v", err)
	}
	release()
	if _, issued, err := m.Poll(); err != nil || !issued {
		t.Errorf("Poll once the trigger can go = %v, %v; want a token", issued, err)
	}
}

// The trigger is gone when writing the token fails, so the request is remembered.
func TestAPollTriesAgainForATokenItCouldNotWrite(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		wait   time.Duration
		issued bool
	}{
		// On Windows each failed save has waited two seconds for a reader before.
		"soon":           {DefaultTTL - time.Minute, true},
		"after its time": {DefaultTTL, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				m := newManager(t, DefaultTTL)
				touch(t, m.TriggerPath())
				// A folder in the token's place.
				token := filepath.Join(filepath.Dir(m.TriggerPath()), TokenName)
				if err := os.Mkdir(token, 0o700); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if _, issued, err := m.Poll(); issued || err == nil {
						t.Fatalf("Poll = %v, %v; want why there is no token", issued, err)
					}
				}
				if err := os.Remove(token); err != nil {
					t.Fatal(err)
				}
				time.Sleep(tt.wait)
				if _, issued, err := m.Poll(); err != nil || issued != tt.issued {
					t.Errorf("Poll = %v, %v; want %v, nil", issued, err, tt.issued)
				}
			})
		})
	}
}

func TestATriggerTakenBackIsNoRequest(t *testing.T) {
	t.Parallel()
	m := newManager(t, DefaultTTL)
	if removed, err := m.removeTrigger(); removed || err != nil {
		t.Errorf("removeTrigger = %v, %v; want false, nil", removed, err)
	}
}
