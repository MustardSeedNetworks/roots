// SPDX-License-Identifier: BUSL-1.1

//go:build !linux

package update

import (
	"os"
	"slices"
)

// flushEachFile makes a copy flush every file as it is written.
const flushEachFile = true

// flushTree makes the names of what was copied into dst durable: the files are
// on the disk already.
func flushTree(dst *os.Root, dirs []string) error {
	for _, name := range slices.Backward(dirs) {
		if err := syncDir(dst, name); err != nil {
			return err
		}
	}
	return nil
}
