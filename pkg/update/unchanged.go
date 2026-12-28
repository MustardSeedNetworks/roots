// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

// An undoing that was cut short, or whose package was refused, may have replaced data that
// the new release never touched: it had not been put on, or never started. An administrator
// who then installs a release has lost nothing, and is not told of data that were replaced.

// unfinishedError is [ErrSuperseded] for an update whose undoing replaced the data by the
// same data. Nothing is left to do or to look at.
type unfinishedError struct{ from, to, running string }

func (e *unfinishedError) Error() string {
	if e.running == e.to {
		return fmt.Sprintf("the update to %s was cut short, and %s has been installed since; the update did not change your data", e.to, e.to)
	}
	return fmt.Sprintf("the update to %s did not finish; %s is installed and running, and the update did not change your data", e.to, e.running)
}

func (*unfinishedError) Unwrap() error { return ErrSuperseded }

// replacedTheSame reports that what the undoing in dir replaced is the same as the copy that
// went live for it. With a copy from a later cut, or one that cannot be read, it is not known.
func (u *Updater) replacedTheSame(dir string) bool {
	copies := copiesIn(dir)
	if _, kept := copies[currentName]; !kept || len(copies) != 1 {
		return false
	}
	same, err := sameData(filepath.Join(dir, stateName), filepath.Join(dir, currentName), u.Product.KeepOnRollback)
	return err == nil && same
}

// sameData compares two copies of a data directory by the names, the kinds and the contents
// of what is in them. What the updater writes there itself does not count, nor what stays
// when the data are replaced.
func sameData(one, other string, stays []string) (bool, error) {
	a, err := opendir.Folder(one)
	if err != nil {
		return false, err
	}
	defer a.Close()
	b, err := opendir.Folder(other)
	if err != nil {
		return false, err
	}
	defer b.Close()
	skip := func(name string) bool { return isOwnFile(name) || slices.Contains(stays, name) }
	inA, err := entriesOf(a, skip)
	if err != nil {
		return false, err
	}
	inB, err := entriesOf(b, skip)
	if err != nil || len(inA) != len(inB) {
		return false, err
	}
	for name, info := range inA {
		with, ok := inB[name]
		if !ok || info.Mode().Type() != with.Mode().Type() || info.Mode().IsRegular() && info.Size() != with.Size() {
			return false, nil
		}
	}
	for name, info := range inA {
		same, sameErr := true, error(nil)
		switch {
		case info.Mode().IsRegular():
			same, sameErr = sameContent(a, b, name)
		case info.Mode().Type() == fs.ModeSymlink:
			same, sameErr = sameLink(a, b, name)
		}
		if sameErr != nil || !same {
			return false, sameErr
		}
	}
	return true, nil
}

// entriesOf are all entries below root but the ones of its top level that skip names.
func entriesOf(root *os.Root, skip func(name string) bool) (map[string]fs.FileInfo, error) {
	entries := map[string]fs.FileInfo{}
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		if skip(name) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		entries[name], err = d.Info()
		return err
	})
	return entries, err
}

func sameLink(a, b *os.Root, name string) (bool, error) {
	one, err := a.Readlink(name)
	if err != nil {
		return false, err
	}
	other, err := b.Readlink(name)
	return one == other, err
}

func sameContent(a, b *os.Root, name string) (bool, error) {
	one, err := a.Open(name)
	if err != nil {
		return false, err
	}
	defer one.Close()
	other, err := b.Open(name)
	if err != nil {
		return false, err
	}
	defer other.Close()
	first, second := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, errOne := io.ReadFull(one, first)
		m, errOther := io.ReadFull(other, second)
		if !bytes.Equal(first[:n], second[:m]) {
			return false, nil
		}
		if ended(errOne) || ended(errOther) {
			return ended(errOne) && ended(errOther), nil
		}
		if err = errors.Join(errOne, errOther); err != nil {
			return false, err
		}
	}
}

// ended reports the end of a file, which [io.ReadFull] can find in the middle of a block.
func ended(err error) bool { return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) }
