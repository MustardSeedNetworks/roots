// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package securedir

import (
	"os"
	"testing"
)

func linkDirectory(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
