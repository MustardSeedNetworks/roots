// SPDX-License-Identifier: BUSL-1.1

// Package hostservice tells a daemon whether it runs as the service that its own
// package installed, holds that service to its package's data directory, and keeps
// a daemon that someone runs by hand out of the Windows service's folders.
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
	// Name is the service's name in the Windows service manager, such as Widget.
	Name string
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

// ErrServiceFolder means a daemon was run by hand on a folder of the installed
// Windows service.
var ErrServiceFolder = errors.New("the folder belongs to the installed service")

// ByHand is what [Service.CheckByHand] looks at.
type ByHand struct {
	// Service are the folders of the installed service: its package's, or the ones
	// its own settings name (winservice.InstalledEnvironment).
	Service []string
	// Used are all folders that this start would open or write in. A relative one
	// is in the working directory, and an empty one is left out.
	Used []string
	// Own says how to run the daemon on folders of its own, for the message: "seed
	// serve --config <file> --cert-dir <folder>".
	Own string
}

// CheckByHand refuses, with [ErrServiceFolder] and what to do instead, when this
// process is not the installed Windows service and h.Used has one of the service's
// folders or one below it. A daemon that an administrator runs leaves files there
// that their own account has access to, and the service refuses those from then on.
// It has to come before anything is opened or written.
//
// Without an installed service every folder is allowed. A folder that cannot be
// looked at is refused, since it could be the service's. Links, short names and
// other names of a folder are followed. This keeps people from a mistake; an
// administrator who wants to can still get past it.
//
// Off Windows it only insists on [Service.Name]: files there have no access list that a hand start
// adds an account to.
func (s Service) CheckByHand(h ByHand) error {
	if s.Name == "" {
		return errors.New("hostservice: Service needs its Windows name")
	}
	return s.checkByHand(h)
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
