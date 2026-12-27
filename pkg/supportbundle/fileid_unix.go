// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package supportbundle

import (
	"io/fs"
	"os"
	"syscall"
)

// fileID is the number the file system gives the file name in dir, which info
// describes, or 0.
func fileID(_ *os.Root, _ string, info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}
