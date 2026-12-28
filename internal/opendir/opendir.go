// SPDX-License-Identifier: BUSL-1.1

// Package opendir opens a directory whose name somebody else can change.
package opendir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ErrNotDirectory refuses anything that is not a directory, a link to one included.
var ErrNotDirectory = errors.New("it is a link or not a directory")

var errReplaced = errors.New("it was replaced while it was opened")

// Folder opens the directory at path as [os.OpenRoot] does, links included, but nothing
// else that is there: with a separator at the end, the system looks whether it is a
// directory before it opens it. TestAPipeIsRefusedAtOnce shows it if that changes. The Name
// of the result can end in the separator. On Windows, a drive alone ("C:") means its top.
func Folder(path string) (*os.Root, error) {
	if path == "" {
		return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
	}
	separator := string(filepath.Separator)
	root, err := os.OpenRoot(strings.TrimRight(path, separator) + separator)
	if err != nil {
		return nil, notOpened(path, err)
	}
	return root, nil
}

// Clean is path without dots and without separators at its end, so that it ends in the
// folder's name. It refuses a path with "..": the system goes up from where a link leads,
// and [filepath.Clean] from where the link is.
func Clean(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	rest := filepath.ToSlash(path[len(filepath.VolumeName(path)):])
	if slices.Contains(strings.Split(rest, "/"), "..") {
		return "", fmt.Errorf("refusing %s: write the folder's full path, without \"..\"", path)
	}
	return filepath.Clean(path), nil
}

// Open opens the directory at path through the one it is in ([In]), after [Clean].
func Open(path string) (*os.Root, error) {
	path, err := Clean(path)
	if err != nil {
		return nil, err
	}
	parent, err := Folder(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return In(parent, filepath.Base(path))
}

// In opens name in parent and follows no link. What was opened is compared with
// what parent listed under that name, so a swap at any point is caught: every
// file read or written through the result is in the directory that was judged.
// Its Name ends in "/.", which [filepath.Clean] and [filepath.Join] take away.
func In(parent *os.Root, name string) (*os.Root, error) { return in(parent, name, func() {}) }

// in calls between once the name has been judged and before it is opened. It relies on
// [os.Root] to keep the dot at the end, and so to open the name before it only as a
// directory. TestAPipeIsRefusedAtOnce shows it if that changes.
func in(parent *os.Root, name string, between func()) (*os.Root, error) {
	listed, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(parent.Name(), name)
	if !listed.IsDir() {
		return nil, fmt.Errorf("refusing %s: %w", path, ErrNotDirectory)
	}
	between()
	// With a dot after it, the system opens name only if it is a directory.
	root, err := parent.OpenRoot(name + "/.")
	if err != nil {
		return nil, notOpened(path, err)
	}
	opened, err := root.Stat(".")
	if err == nil && !os.SameFile(listed, opened) {
		err = fmt.Errorf("refusing %s: %w", path, errReplaced)
	}
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return root, nil
}

// notOpened is err with the path as the caller knows it.
func notOpened(path string, err error) error {
	if at, ok := errors.AsType[*os.PathError](err); ok {
		return &os.PathError{Op: "open", Path: path, Err: at.Err}
	}
	return err
}
