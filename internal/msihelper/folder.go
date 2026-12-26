// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// programName is what the package's steps start in the folder.
const programName = "helper.exe"

// dropTimeout is for a program that has just ended, which Windows or a virus
// scanner can hold a moment longer.
const dropTimeout = 15 * time.Second

// folder is the program's own, for this product and version: during an upgrade the
// older package's removal runs inside the newer one's install, each with its own.
func (p Product) folder(programs string) string {
	return filepath.Join(programs, p.Name+"-setup-"+p.Version)
}

// place makes the folder, which only the system and administrators can open from
// the start, and copies exe into it. What an install that was cut off left there
// goes first, all but its [findings]; a folder that others can change is refused.
func place(dir, exe string, out io.Writer) error {
	left, err := verified(dir)
	if err != nil {
		return err
	}
	if left {
		_, _ = fmt.Fprintln(out, "Using the folder of an install that was cut off:", dir)
		if err = removeRest(dir); err != nil {
			return err
		}
	} else if err = securedir.Ensure(dir, securedir.Options{}); err != nil {
		return fmt.Errorf("make the installer's own folder: %w", err)
	}
	if err = copyProgram(filepath.Join(dir, programName), exe); err != nil {
		clean := drop
		if left {
			clean = removeRest // the findings of the earlier try are still needed
		}
		return errors.Join(fmt.Errorf("copy the installer's own program: %w", err), clean(dir))
	}
	return nil
}

func removeRest(dir string) error {
	entries, err := os.ReadDir(dir)
	for _, entry := range entries {
		if entry.Name() != findingsName {
			err = errors.Join(err, removeSoon(filepath.Join(dir, entry.Name())))
		}
	}
	return err
}

func copyProgram(to, from string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(target, source)
	return errors.Join(err, target.Close())
}

// drop removes the folder, and nothing if it is not there.
func drop(dir string) error {
	there, err := verified(dir)
	if err != nil || !there {
		return err
	}
	return removeSoon(dir)
}

// verified is whether the folder is there. One that is not the installer's is an
// error.
func verified(dir string) (bool, error) {
	err := securedir.Verify(dir, securedir.Options{})
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("the installer did not make this folder, or somebody else could change it. "+
			"Look at what is in it, remove it and run the installer again: %w", err)
	}
	return true, nil
}

func removeSoon(path string) error {
	for end := time.Now().Add(dropTimeout); ; time.Sleep(200 * time.Millisecond) {
		err := os.RemoveAll(path)
		if err == nil {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("remove what the installer put into its own folder: %w", err)
		}
	}
}
