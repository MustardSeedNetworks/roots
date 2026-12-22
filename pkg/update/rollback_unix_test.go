// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"os"
	"testing"
)

const worldWritable os.FileMode = 0o777

func letAnyoneWrite(t *testing.T, dir string) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = root.Chmod(".", worldWritable); err != nil {
		t.Fatal(err)
	}
}
