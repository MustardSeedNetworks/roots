// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"os"
	"testing"
)

func letAnyoneWrite(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o777); err != nil { // #nosec G302 -- the case under test
		t.Fatal(err)
	}
}
