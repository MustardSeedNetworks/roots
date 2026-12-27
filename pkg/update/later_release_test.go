// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// laterReleaseWaits installs a release by hand over an unfinished update or rollback. It can
// itself be half installed while another program holds the package manager.
func laterReleaseWaits(t *testing.T, prepare func(*fixture), hold func(held bool)) {
	t.Helper()
	for name, start := range map[string]func(*testing.T) *fixture{"update": failingUpdate, "rollback": askedToRollBack} {
		t.Run(name, func(t *testing.T) {
			waited := 0
			for at := 1; ; at++ {
				hold(false)
				f := start(t)
				prepare(f)
				count := 0
				step := func() {
					if count++; count == at {
						panic(powerCut{})
					}
				}
				f.updater.Method = steppedMethod{f.method, step}
				if !cutAt(t, f.updater, step) {
					break
				}
				if !f.unfinished() {
					continue
				}
				f.updater.Method, f.updater.Running = f.method, "0.30.0"
				f.updater.Source = fakeSource{latest: "v0.30.0"}
				healthy := 0
				f.updater.Health = func(context.Context, string) error { healthy++; return nil }
				data := func() string { // it is not there while the folders change places
					b, err := os.ReadFile(filepath.Join(f.dataDir, "widget.db"))
					if err != nil && !errors.Is(err, fs.ErrNotExist) {
						t.Fatal(err)
					}
					return string(b)
				}
				saved, calls := data(), len(f.method.calls)
				hold(true)
				_, err := f.updater.Run(t.Context())
				if did := f.method.calls[calls:]; err == nil || !strings.Contains(err.Error(), "It goes on by itself") ||
					strings.Contains(err.Error(), "saved until then") || len(did) != 0 || healthy != 0 || !f.unfinished() || data() != saved {
					t.Fatalf("step %d: Run = %v, unfinished: %v, looked %d times, and it did %v", at, err, f.unfinished(), healthy, did)
				}
				waited++
				hold(false)
				if _, err = f.updater.Run(t.Context()); !errors.Is(err, update.ErrSuperseded) || f.unfinished() {
					t.Fatalf("step %d: once it is free, Run = %v, unfinished: %v", at, err, f.unfinished())
				}
			}
			if waited == 0 {
				t.Error("no run had to wait, so this shows nothing")
			}
		})
	}
}

// The state of Windows Installer is stood in for, so this runs everywhere.
func TestALaterReleaseWaitsForWindowsInstallerToo(t *testing.T) {
	atWork := false
	t.Cleanup(update.Installing(func() bool { return atWork }))
	laterReleaseWaits(t, func(*fixture) {}, func(held bool) { atWork = held })
}
