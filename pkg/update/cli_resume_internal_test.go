// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The timer settles an update that was cut short even while updates are off:
// the service may not start until it has.
func TestCLIScheduledSettlesACutShortUpdateWhateverTheMode(t *testing.T) {
	for _, mode := range []string{"off", "check", "automatic"} {
		t.Run(mode, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"`+mode+`"}`)
			c, _, _ := testCLI(t, dataDir)
			c.updater = func(context.Context, string) (*Updater, error) {
				return &Updater{
					Product: c.Product, Verifier: plainInstall{}, Source: latestSource{err: errors.New("no network")},
					Method: plainInstall{}, DataDir: dataDir, DataDirTrust: c.DataDirTrust, Running: "1.3.0",
					Health: c.DaemonHealth,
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
			if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Fatalf("Run = %v", err)
			}
			if _, err = os.Lstat(filepath.Join(work, attemptName)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the attempt is still open: %v", err)
			}
		})
	}
}
