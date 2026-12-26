// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SameFile reports whether a and b are one file or directory, whatever way they are
// written: through a link or a junction, and on Windows with a short name, in
// another case or with a \\?\ prefix. Two that exist are compared by what the
// file system says they are, on Windows the volume and the number of the file, and
// never by name. Two that do not exist yet are one if they have the same name in the
// same directory. On Windows that leaves out the case, also in a directory that tells
// it apart, where they would become two. One that exists is never one that does not.
//
// An error means that it cannot tell. The caller decides what that means: for the
// trust in a service's directory, it must not count as another directory.
func SameFile(a, b string) (bool, error) {
	a, err := filepath.Abs(a)
	if err != nil {
		return false, err
	}
	if b, err = filepath.Abs(b); err != nil {
		return false, err
	}
	first, err := statIfThere(a)
	if err != nil {
		return false, err
	}
	second, err := statIfThere(b)
	if err != nil {
		return false, err
	}
	if first != nil && second != nil {
		return os.SameFile(first, second), nil
	}
	dirA, dirB := filepath.Dir(a), filepath.Dir(b)
	if first != nil || second != nil || !sameNewName(filepath.Base(a), filepath.Base(b)) {
		return false, nil
	}
	if dirA == a || dirB == b { // a volume that is not there
		return dirA == a && dirB == b && sameNewName(a, b), nil
	}
	return SameFile(dirA, dirB)
}

// statIfThere is nil without an error for a path where nothing is. A link that
// leads nowhere is there, and what it stands for is not known.
func statIfThere(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if err == nil && !os.SameFile(info, info) {
		return statOpened(path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return info, err
	}
	if _, linkErr := os.Lstat(path); linkErr == nil {
		return nil, fmt.Errorf("the link %s leads nowhere: %w", path, err)
	}
	return nil, nil
}

// statOpened is for what os.SameFile cannot tell apart. On Windows, os.Stat asks the
// directory, and os.SameFile calls a file that it may not open another one than any
// other. Opening it says why.
func statOpened(path string) (os.FileInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}

// sameNewName reports whether two names in one directory would be one file.
func sameNewName(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// MayBeSameFile is [SameFile] for whoever has to treat b specially and must not miss
// it: it is true also when that cannot tell. Not so for a user who may not see one of
// them ([OutOfSight]).
func MayBeSameFile(a, b string) bool {
	same, err := SameFile(a, b)
	return same || err != nil && !OutOfSight(err)
}

// OutOfSight reports that err keeps the caller from looking at something, and that
// the caller is no administrator. Whoever may not see what is a service's could not
// write it either, so what they do write is their own.
func OutOfSight(err error) bool { return errors.Is(err, fs.ErrPermission) && !elevated() }
