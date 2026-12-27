// SPDX-License-Identifier: BUSL-1.1

//go:build !unix && !windows

package supportbundle

import (
	"io/fs"
	"os"
)

func fileID(*os.Root, string, fs.FileInfo) uint64 { return 0 }
