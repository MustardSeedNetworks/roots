// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/servicefiles"
)

// checkFolders ends the install while the service still runs if the service would not
// start on its data.
//
// First it repairs what `setup reset` repairs, which the package runs only after it has
// stopped the service. Then it only looks, as the product's updater does. A repair stays if
// the install ends for another reason.
//
// It knows the folders of a service without settings of its own. A certificate folder that
// the service's environment names is neither repaired nor checked.
func checkFolders(s setup) error {
	if missing(s.data) {
		return nil // a first install: the package or the service makes it
	}
	names := s.ServiceDirs
	if len(names) == 0 {
		names = []string{""}
	}
	// Backups and certificates are looked for in the first of the folders only.
	first := filepath.Join(s.data, names[0])
	layout := servicefiles.Layout{Backups: filepath.Join(first, s.BackupDir), Certs: filepath.Join(first, "certs")}
	for _, name := range names {
		dir := filepath.Join(s.data, name)
		if missing(dir) {
			s.sayMissing(dir)
			continue
		}
		layout.Dirs = append(layout.Dirs, dir)
	}
	restored, err := layout.Restore()
	for _, name := range restored {
		s.say("Restored the access of %s for the service.", name)
	}
	for _, dir := range layout.Dirs {
		if err != nil {
			break
		}
		err = servicefiles.CheckLive(context.Background(), verify, dir)
	}
	if err != nil {
		return wouldNotStart(err)
	}
	return nil
}

func verify(dir string) error {
	dir, err := securedir.Canonical(dir, securedir.Options{})
	if err != nil {
		return err
	}
	return securedir.Verify(dir, securedir.Options{})
}

func missing(dir string) bool {
	_, err := os.Lstat(dir)
	return errors.Is(err, fs.ErrNotExist)
}

// sayMissing makes a wrong name in the package visible. The service may only not have made
// the folder yet, so the install goes on.
func (s setup) sayMissing(dir string) {
	text := fmt.Sprintf("Installer of %s %s: %s is not there, so it was not checked before the service stops.", s.Name, s.Version, dir)
	s.say("%s", text)
	// This step runs out of the package, where nothing it writes gets into the log.
	if err := s.report(s.Service, text); err != nil {
		s.say("This could not be written to the event log: %v", err)
	}
}

func wouldNotStart(cause error) error {
	err := fmt.Errorf("the service would not start on its data, so nothing was installed and the service was left as it was: %w", cause)
	if advice := servicefiles.Advice(cause); advice != "" {
		err = fmt.Errorf("%w\n%s", err, advice)
	}
	return err
}
