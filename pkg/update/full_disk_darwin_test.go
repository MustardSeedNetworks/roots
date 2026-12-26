// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// smallDisk mounts a file system of its own.
func smallDisk(t *testing.T) string {
	t.Helper()
	ctx := context.WithoutCancel(t.Context()) // for the cleanup as well
	image, mounted := filepath.Join(outsideTempDir(t), "small.dmg"), outsideTempDir(t)
	hdiutil := func(args ...string) error {
		if out, err := exec.CommandContext(ctx, "hdiutil", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("hdiutil %v: %w\n%s", args, err, out)
		}
		return nil
	}
	run := func(args ...string) {
		t.Helper()
		if err := hdiutil(args...); err != nil {
			t.Fatal(err)
		}
	}
	run("create", "-quiet", "-megabytes", strconv.Itoa(smallDiskMB), "-fs", "APFS", "-volname", "small", image)
	run("attach", "-quiet", "-nobrowse", "-owners", "on", "-mountpoint", mounted, image)
	t.Cleanup(func() {
		// The system can keep a disk busy for a while after its last file was closed.
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
			err := hdiutil("detach", "-quiet", "-force", mounted)
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Error(err)
				return
			}
		}
	})
	return mounted
}
