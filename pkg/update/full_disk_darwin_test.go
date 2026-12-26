// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// smallDisk mounts a file system of its own.
func smallDisk(t *testing.T) string {
	t.Helper()
	ctx := context.WithoutCancel(t.Context()) // for the cleanup as well
	image, mounted := filepath.Join(outsideTempDir(t), "small.dmg"), outsideTempDir(t)
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(ctx, "hdiutil", args...).CombinedOutput(); err != nil {
			t.Fatalf("hdiutil %v: %v\n%s", args, err, out)
		}
	}
	run("create", "-quiet", "-megabytes", strconv.Itoa(smallDiskMB), "-fs", "APFS", "-volname", "small", image)
	run("attach", "-quiet", "-nobrowse", "-owners", "on", "-mountpoint", mounted, image)
	t.Cleanup(func() { run("detach", "-quiet", "-force", mounted) })
	return mounted
}
