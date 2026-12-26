// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func TestWhichErrorsAreAFullDisk(t *testing.T) {
	for err, full := range map[error]bool{
		windows.ERROR_DISK_FULL:           true,
		windows.ERROR_HANDLE_DISK_FULL:    true,
		windows.ERROR_DISK_QUOTA_EXCEEDED: true,
		windows.ERROR_ACCESS_DENIED:       false,
	} {
		if got := update.DiskFull(&os.PathError{Op: "write", Path: "widget.db", Err: err}); got != full {
			t.Errorf("%v is a full disk: %v, want %v", err, got, full)
		}
	}
}
