// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

import "os"

// rename is [os.Rename]: only Windows refuses it for a file that is open.
func rename(from, to string) error { return os.Rename(from, to) }

// renameDurably is rename: syncDirs puts it on the disk.
func renameDurably(from, to string) error { return rename(from, to) }
