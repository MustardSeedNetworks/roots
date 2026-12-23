// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// The service would not come up again on such a directory, in the new release or
// the old one, so neither an update nor a rollback may stop it.
func TestARefusedServiceDirStopsNothing(t *testing.T) {
	for name, rollback := range map[string]bool{"update": false, "rollback": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "0.28.0", "v0.29.0")
			if rollback {
				if _, err := f.updater.Run(t.Context()); err != nil {
					t.Fatal(err)
				}
				f.updater.Running = "0.29.0"
				requestRollback(t, f.dataDir)
			}
			before := slices.Clone(f.method.calls)
			f.updater.ServiceDirs = []string{f.dataDir, "certs"}
			update.SetVerifyDir(f.updater, func(dir string) error {
				if dir == "certs" {
					return securedir.ErrUntrustedOwner
				}
				return nil
			})
			_, err := f.updater.Run(t.Context())
			if !errors.Is(err, update.ErrServiceDir) || !errors.Is(err, securedir.ErrUntrustedOwner) {
				t.Fatalf("Run = %v; want a refusal", err)
			}
			if !slices.Equal(f.method.calls, before) {
				t.Fatalf("the service was touched: %v", f.method.calls[len(before):])
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*")); len(left) > 0 {
				t.Fatalf("the refusal left %v", left)
			}

			// Repaired, the same thing works.
			update.SetVerifyDir(f.updater, func(string) error { return nil })
			if rollback {
				requestRollback(t, f.dataDir)
			}
			if _, err = f.updater.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The service is running during the check, and its files come and go.
func TestAFileThatGoesAwayRefusesNoUpdate(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	tries := 0
	update.SetVerifyDir(f.updater, func(string) error {
		if tries++; tries == 1 {
			return errors.New("open widget.db-journal: it is gone")
		}
		return nil
	})
	if _, err := f.updater.Run(t.Context()); err != nil || tries != 2 {
		t.Fatalf("Run = %v after %d checks", err, tries)
	}
}
