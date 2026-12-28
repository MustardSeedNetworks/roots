// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/MustardSeedNetworks/roots/internal/flush"
	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

// syncDir makes the names in a directory durable.
func syncDir(root *os.Root, name string) error {
	dir, err := root.Open(name)
	if err != nil {
		return err
	}
	err = flush.File(dir)
	if closeErr := dir.Close(); err == nil {
		err = closeErr
	}
	return err
}

// syncParents makes a rename between two directories durable. It failing does
// not undo the rename, so there is nothing to report.
func syncParents(paths ...string) {
	for _, path := range paths {
		if parent, err := opendir.Folder(filepath.Dir(path)); err == nil {
			_ = syncDir(parent, ".")
			_ = parent.Close()
		}
	}
}

// linkEntry gives a file of from a second name in to.
func linkEntry(from, to *os.Root, name string) error {
	a, err := from.Open(".")
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := to.Open(".")
	if err != nil {
		return err
	}
	defer b.Close()
	return unix.Linkat(int(a.Fd()), name, int(b.Fd()), name, 0)
}

// onlyAttributes refuses a directory with an extended attribute that is not in
// known. Access control lists are such attributes.
func onlyAttributes(dir *os.File, known ...string) error {
	size, err := unix.Flistxattr(int(dir.Fd()), nil)
	if errors.Is(err, unix.ENOTSUP) || err == nil && size == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	names := make([]byte, size)
	if size, err = unix.Flistxattr(int(dir.Fd()), names); err != nil {
		return err
	}
	for name := range strings.SplitSeq(strings.TrimRight(string(names[:size]), "\x00"), "\x00") {
		if !slices.Contains(known, name) {
			return fmt.Errorf("%s has the attribute %s", filepath.Clean(dir.Name()), name)
		}
	}
	return nil
}
