// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

import "os"

// rename is [os.Rename]: only Windows refuses it for a file that is open.
func rename(from, to string) error { return os.Rename(from, to) }

// renameDurably is rename: syncDirs puts it on the disk.
func renameDurably(from, to string) error { return rename(from, to) }

// dirsFlush says that [syncDir] puts the names in a directory on the disk.
const dirsFlush = true

// patiently is for Windows, where a file that something else has open cannot be changed.
func patiently(change func() error) error { return change() }
