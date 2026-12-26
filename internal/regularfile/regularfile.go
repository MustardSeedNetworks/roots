// SPDX-License-Identifier: BUSL-1.1

// Package regularfile reads files in a directory that a less trusted account can write
// to, as root may do in the service's data directory.
package regularfile

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// ErrNot is something else where the file belongs.
var ErrNot = errors.New("it is a link or not a regular file; remove it")

// Open opens the regular file name in root to read it. What the name leads to is judged
// first: a pipe would hold up whoever opens it.
func Open(root *os.Root, name string) (*os.File, error) {
	listed, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !listed.Mode().IsRegular() {
		return nil, ErrNot
	}
	// Another file may have taken its place since, as a save does. So the open must not
	// wait either, and what it gave is judged again.
	file, err := root.OpenFile(name, os.O_RDONLY|openNonblock, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err == nil && !opened.Mode().IsRegular() {
		err = ErrNot
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// ReadAll is the content of file, of up to limit bytes.
func ReadAll(file *os.File, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file.Name(), err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", file.Name(), limit)
	}
	return data, nil
}

// Read is the content of the regular file name in root, of up to limit bytes.
func Read(root *os.Root, name string, limit int64) ([]byte, error) {
	file, err := Open(root, name)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	defer file.Close()
	return ReadAll(file, limit)
}
