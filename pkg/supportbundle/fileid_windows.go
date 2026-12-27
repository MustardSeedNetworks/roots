// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"io/fs"
	"os"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// fileID is the number the file system gives the file name in dir, or 0. The
// file has to be opened for it: [os.SameFile] knows the number and does not tell.
func fileID(dir *os.Root, name string, _ fs.FileInfo) uint64 {
	file, err := securedir.OpenForBackup(dir, name)
	if err != nil {
		return 0
	}
	defer func() { _ = file.Close() }()
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return 0
	}
	return uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
}
