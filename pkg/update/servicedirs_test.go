// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/release"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/supportbundle"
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

// A copy made now would keep files of two states as the way back.
func TestAnUnfinishedRestoreStopsNothing(t *testing.T) {
	f := newFixture(t, "0.28.0", "v0.29.0")
	record := filepath.Join(f.dataDir, ".restore-install")
	if err := os.WriteFile(record, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := slices.Clone(f.method.calls)
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, supportbundle.ErrUnfinished) {
		t.Fatalf("Run = %v; want a refusal", err)
	}
	if !slices.Equal(f.method.calls, before) {
		t.Fatalf("the service was touched: %v", f.method.calls[len(before):])
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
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

type countingFetcher struct {
	fakeFetcher
	fetched *int
}

func (c countingFetcher) Fetch(ctx context.Context, src release.Source, tag, asset, dir string) (string, error) {
	*c.fetched++
	return c.fakeFetcher.Fetch(ctx, src, tag, asset, dir)
}

// An automatic update is tried every day, so it is refused before the download.
// A check that itself fails says so, and not that the service would not start.
func TestAFailedServiceDirCheckDownloadsNothing(t *testing.T) {
	for name, tt := range map[string]struct {
		err     error
		refused bool
		says    string
	}{
		"refused":   {err: securedir.ErrUntrustedOwner, refused: true},
		"a link":    {err: securedir.ErrReparsePoint, refused: true, says: "If you did not make the link, remove it."},
		"unchecked": {err: errors.New("the disk does not answer")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "0.28.0", "v0.29.0")
			fetched := 0
			f.updater.Verifier = countingFetcher{fetched: &fetched}
			update.SetVerifyDir(f.updater, func(string) error { return tt.err })
			_, err := f.updater.Run(t.Context())
			if !errors.Is(err, tt.err) || errors.Is(err, update.ErrServiceDir) != tt.refused || !strings.Contains(err.Error(), tt.says) {
				t.Fatalf("Run = %v; want a refusal: %t, that says %q", err, tt.refused, tt.says)
			}
			if fetched > 0 || len(f.method.calls) > 0 {
				t.Fatalf("%d downloads, service calls %v", fetched, f.method.calls)
			}
		})
	}
}

// Without a service nothing else looks at the data before an update on Windows,
// which cannot go back to data with a link in it.
func TestALinkInTheDataIsNamed(t *testing.T) {
	for name, tc := range map[string]struct {
		kept    []string
		refused bool
	}{
		"in the data":                {refused: true},
		"in what stays in its place": {kept: []string{"certs"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.28.0", "v0.29.0")
			f.updater.Product.KeepOnRollback = tc.kept
			if err := os.RemoveAll(filepath.Join(f.dataDir, "current.db")); err != nil { // the fixture's own link
				t.Fatal(err)
			}
			link := filepath.Join(f.dataDir, "certs", "server.crt")
			if err := errors.Join(update.CheckNoLinks(f.updater), os.Mkdir(filepath.Dir(link), 0o700)); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(t.TempDir(), "server.crt"), link); err != nil {
				t.Skipf("no links here: %v", err)
			}
			err := update.CheckNoLinks(f.updater)
			if errors.Is(err, update.ErrLinkInData) != tc.refused || tc.refused && !strings.Contains(err.Error(), link) {
				t.Fatalf("got %v, want the link named: %t", err, tc.refused)
			}
			if runtime.GOOS != "windows" {
				return
			}
			if _, err = f.updater.Run(t.Context()); errors.Is(err, update.ErrLinkInData) != tc.refused {
				t.Errorf("Run = %v, want a refusal: %t", err, tc.refused)
			}
			if tc.refused && len(f.method.calls) > 0 {
				t.Errorf("the refusal did %v", f.method.calls)
			}
		})
	}
}
