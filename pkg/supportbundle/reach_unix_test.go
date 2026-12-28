// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package supportbundle

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/internal/pathowner"
)

func TestReachOfAHomeBehindALink(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	home, link := filepath.Join(base, "home"), filepath.Join(base, "link")
	if err := errors.Join(os.Mkdir(home, 0o700), os.Symlink("home", link)); err != nil {
		t.Fatal(err)
	}
	root, err := opendir.Folder(link)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = checkReach(root, []*os.Root{root}); err != nil {
		t.Error(err)
	}
	// Whoever owns the link counts, so it must not be passed over.
	walk := func(path string) (asked int) {
		if _, walkErr := pathowner.Walk(path, func(int) bool { asked++; return true }); walkErr != nil {
			t.Error(walkErr)
		}
		return asked
	}
	direct, want := walk(home), walk(link)
	for _, name := range []string{root.Name(), link + "/."} {
		if got := walk(name); want <= direct || got != want {
			t.Errorf("asked about %d owners on the way to %q, %d by the link, %d without it", got, name, want, direct)
		}
	}
}
