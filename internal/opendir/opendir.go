// SPDX-License-Identifier: BUSL-1.1

// Package opendir opens a directory whose name somebody else can change.
package opendir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrNotDirectory refuses anything that is not a directory, a link to one included.
var ErrNotDirectory = errors.New("it is a link or not a directory")

var errReplaced = errors.New("it was replaced while it was opened")

// Open opens the directory at path through the one it is in ([In]).
func Open(path string) (*os.Root, error) {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return In(parent, filepath.Base(path))
}

// In opens name in parent and follows no link. What was opened is compared with
// what parent listed under that name, so a swap at any point is caught: every
// file read or written through the result is in the directory that was judged.
func In(parent *os.Root, name string) (*os.Root, error) { return in(parent, name, func() {}) }

// in calls between once the name has been judged and before it is opened.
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
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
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
