// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package securedir

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// TestWriteFileFlushesTheDirectoryLast checks that the directory is flushed once
// the new file has its name, and that a flush that fails is not called a success.
func TestWriteFileFlushesTheDirectoryLast(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "data")
	if err = Ensure(dir, Options{}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "tokens.json")
	t.Cleanup(func() { flushDir = unix.Fsync })

	var atFlush string
	flushDir = func(fd int) error {
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Error(readErr)
		}
		atFlush = string(content)
		return unix.Fsync(fd)
	}
	if err = WriteFile(path, []byte("new"), Options{}); err != nil || atFlush != "new" {
		t.Errorf("WriteFile = %v; at the flush the file held %q, want the new content", err, atFlush)
	}

	flushDir = func(int) error { return unix.EIO }
	if err = WriteFile(path, []byte("newer"), Options{}); !errors.Is(err, unix.EIO) {
		t.Errorf("WriteFile with a directory that cannot be flushed = %v, want EIO", err)
	}
}
