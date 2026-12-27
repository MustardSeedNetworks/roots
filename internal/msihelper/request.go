// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// dropRequest removes an update that somebody asked for and that has not begun. The data
// stay after an uninstall, and the next install would begin with it. Hardly anything writes one
// any more: the service is gone, and [checkUpdate] refuses the uninstall while an updater runs,
// unless the program cannot answer.
//
// The request is with the data, which some products keep in their folder and others in the
// folder data below it.
func dropRequest(s setup) error {
	var left []string
	dropped := false
	dirs := []string{s.data, filepath.Join(s.data, "data")}
	for _, dir := range dirs {
		switch err := dropRequestIn(dir); {
		case err == nil:
			dropped = true
			s.say("Removed the update that waited in %s", dir)
		case !errors.Is(err, fs.ErrNotExist):
			left = append(left, fmt.Sprintf("An update that somebody asked for may still wait in %s (%v). If %s is installed again, "+
				"it can begin with that. Delete %s there by hand", dir, err, s.Name, updateRequest))
		}
	}
	if !dropped && len(left) == 0 {
		s.say("No update waited in %s", strings.Join(dirs, " or "))
	}
	return s.leave("DiscardSettings", strings.Join(left, "\n"))
}

// dropRequestIn removes the request from dir. The data can be behind a link that an
// administrator made, so it looks where a new file in dir would be. Where anybody else
// could change what is in dir, it removes nothing.
func dropRequestIn(dir string) error {
	inside, err := securedir.Canonical(filepath.Join(dir, rand.Text()), securedir.Options{})
	if err != nil {
		return unlessNothing(dir, err)
	}
	folder, err := os.OpenRoot(filepath.Dir(inside))
	if err != nil {
		return unlessNothing(dir, err)
	}
	defer folder.Close()
	info, err := folder.Lstat(updateRequest)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a folder", updateRequest)
	}
	return folder.Remove(updateRequest)
}

// unlessNothing keeps err from looking as if there were no dir when there is a link, such
// as to a disk that is not plugged in.
func unlessNothing(dir string, err error) error {
	if target, linkErr := os.Readlink(dir); linkErr == nil && errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("it leads to %s, which is not there", target)
	}
	return err
}
