// SPDX-License-Identifier: BUSL-1.1

// Package hostservice tells a daemon whether it runs as the service that its own
// package installed, and holds that service to its package's data directory.
//
// The package's service, its update job and the job's trigger all name one
// directory. A setting for the service alone moves only the service: an update
// then copies and restores the wrong directory, while the new release converts
// the one the service uses. So the service refuses another directory before it
// opens anything in it, and an update to a release that refuses is undone with
// that directory as it was.
package hostservice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// ErrMovedData means the package's service was given another place for its data, or
// for the settings that say where its data is, than the package's own.
var ErrMovedData = errors.New("the installed service was given a directory of its own")

// Service names the service that a product's package installs.
type Service struct {
	// Unit is the systemd unit, such as widget.service.
	Unit string
	// Label is the launchd label, such as com.widget.
	Label string
	// DataDir is the data directory that the package gives the service.
	DataDir string
}

// CheckDataDir refuses dir, with [ErrMovedData] and what to do instead, when
// this process is the service and dir is not its package's directory. It opens
// nothing in dir, and has to come before anything that does. A daemon that
// someone runs by hand may use any directory, and so may a Windows service, whose
// own settings its update job reads.
//
// Where [Service.Running] cannot tell, this process counts as run by hand.
func (s Service) CheckDataDir(dir string) error {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // the message has to say where, whatever the service works in
	}
	if sameDir(dir, s.DataDir) || !s.Running() {
		return nil
	}
	keep := fmt.Sprintf("To keep the data on another disk, mount the disk at %s, or bind the directory there", s.DataDir)
	if runtime.GOOS == "darwin" {
		// The package's directory can hold the program too, and there are no binds.
		keep = "To go on with that data, bring it over to " + s.DataDir + ": the release notes have the steps"
	}
	return fmt.Errorf("%w: its data is in %s, and its updates work on %s. Nothing in either was changed. "+
		"Remove that setting. %s", ErrMovedData, dir, s.DataDir, keep)
}

// sameDir compares by identity, so a link or another spelling of the same
// directory passes. One that does not exist yet is compared by name.
func sameDir(dir, own string) bool {
	if dir == filepath.Clean(own) {
		return true
	}
	got, gotErr := os.Stat(dir)
	want, wantErr := os.Stat(own)
	return gotErr == nil && wantErr == nil && os.SameFile(got, want)
}
