// SPDX-License-Identifier: BUSL-1.1

package runas

import (
	"fmt"
	"os"
)

func ownerOf([]string) error { return nil }

func controllerOf(string) (string, error) { return "", nil }

func openFile(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", ErrNotServiceFile, path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return regular(path, file, anyFile)
}
