// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const holdOpenEnv = "UPDATE_TEST_HOLD_OPEN"

// TestHoldOpen is the running executable of the test below, not a test.
func TestHoldOpen(t *testing.T) {
	if os.Getenv(holdOpenEnv) == "" {
		t.Skip("helper process")
	}
	time.Sleep(time.Minute)
}

// The verb is the installed executable. An update that fails is undone in the
// same process, so the executable it moved aside first is still running when
// the previous one goes back.
func TestReplaceBinaryTwiceWhileItRuns(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err = dir.WriteFile("widget.exe", body, 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir.Name(), "widget.exe")
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestHoldOpen$")
	cmd.Env = append(os.Environ(), holdOpenEnv+"=1")
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	t.Cleanup(stop)

	for _, content := range []string{"new", "previous"} {
		err = replaceBinary(exe, func(w io.Writer) error { _, writeErr := io.WriteString(w, content); return writeErr })
		if err != nil {
			t.Fatalf("install %q: %v", content, err)
		}
		if got, readErr := os.ReadFile(exe); readErr != nil || string(got) != content {
			t.Fatalf("installed %q, %v; want %q", got, readErr, content)
		}
	}

	stop()
	removeOldBinaries(exe)
	if left, globErr := filepath.Glob(exe + ".*"); globErr != nil || len(left) > 0 {
		t.Fatalf("nothing runs any more, and %q is left (%v)", left, globErr)
	}
}
