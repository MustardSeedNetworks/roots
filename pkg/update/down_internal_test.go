// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type stoppedInstall struct{ plainInstall }

func (stoppedInstall) Down(context.Context) (bool, error) { return true, nil }

func TestCLIScheduledWhileTheServiceIsStopped(t *testing.T) {
	for name, asked := range map[string]bool{"nobody asked": false, "a request waits": true} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"automatic"}`)
			c, out, logged := testCLI(t, dataDir)
			c.updater = func(context.Context, string) (*Updater, error) {
				return &Updater{
					Product: c.Product, Verifier: plainInstall{}, Source: latestSource{tag: "v1.3.0"}, Method: stoppedInstall{},
					DataDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running, Health: c.DaemonHealth,
				}, nil
			}
			before := Status{At: time.Now().UTC().Truncate(time.Second), Outcome: OutcomeUpToDate, From: "1.2.0"}
			if err := SaveStatus(dataDir, before); err != nil {
				t.Fatal(err)
			}
			if asked {
				if err := SaveRequest(dataDir, Request{
					Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: time.Now(), By: "admin", Version: "1.3.0",
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Run(t.Context(), Args{Scheduled: true}); err != nil {
				t.Fatalf("Run = %v", err)
			}
			status, _, err := LoadStatus(dataDir)
			if err != nil {
				t.Fatal(err)
			}
			said := strings.Count(logged.String(), "level=INFO msg=\"no update was installed: the service is stopped or disabled\"")
			switch {
			case asked && (status.Outcome != OutcomeInstalled || said != 0):
				t.Errorf("status %+v, log %q; want an update", status, logged)
			case !asked && (status != before || said != 1 || out.Len() != 0):
				t.Errorf("status %+v, output %q, log %q; want one line in the log only", status, out, logged)
			case !asked && (strings.Contains(logged.String(), "level=WARN") || strings.Contains(logged.String(), "level=ERROR")):
				t.Errorf("log %q", logged)
			}
		})
	}
}
