// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package runas

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/internal/pathowner"
)

// readOnly does not wait: opening a pipe would, until somebody writes to it.
const readOnly = os.O_RDONLY | syscall.O_NONBLOCK

func openFile(path string) (*os.File, error) {
	if os.Geteuid() != rootUID {
		return openAny(path)
	}
	reach, err := pathowner.Walk(path, func(uid int) bool { return uid == rootUID })
	if err != nil {
		return nil, err
	}
	if reach.Entry == "" { // only root can change what the path leads to
		return openAny(path)
	}
	file, err := openWithin(reach)
	if err != nil {
		return nil, fmt.Errorf("read %s, without leaving %s, which other accounts can change (if a link leads elsewhere, name the real path): %w",
			path, reach.Entry, err)
	}
	return regular(path, file, func(info os.FileInfo) bool { return couldRead(reach.Owner, info) })
}

// couldRead reports whether owner could have read the opened file itself. In a
// shared directory of root's, where owner is nil, that is whether everyone could.
func couldRead(owner *pathowner.Account, info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case !ok:
		return false
	case owner != nil && int(st.Uid) == owner.UID:
		return true
	case st.Nlink != 1:
		return false // a second name for a file elsewhere, where it may be out of reach
	}
	const groupRead, othersRead = 0o040, 0o004
	mode := info.Mode().Perm()
	return mode&othersRead != 0 ||
		owner != nil && mode&groupRead != 0 && slices.Contains(groupsOf(account(*owner)), int(st.Gid))
}

func openAny(path string) (*os.File, error) {
	file, err := os.OpenFile(path, readOnly, 0)
	if err != nil {
		return nil, err
	}
	return regular(path, file, anyFile)
}

// openWithin opens what reach leads to without leaving the directory that others
// can change. The name of that directory is not theirs to change.
func openWithin(reach pathowner.Reach) (*os.File, error) {
	if reach.Rest == "" {
		file, err := os.OpenFile(reach.Entry, readOnly|syscall.O_NOFOLLOW, 0)
		if errors.Is(err, syscall.ELOOP) {
			err = ErrNotServiceFile
		}
		return file, err
	}
	dir, err := opendir.Open(reach.Entry)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.OpenFile(filepath.Clean(reach.Rest), readOnly, 0)
}
