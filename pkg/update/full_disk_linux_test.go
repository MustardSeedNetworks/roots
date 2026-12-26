// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// smallDisk mounts a file system of its own, which only root can: ext4, or a
// tmpfs in a container, which has no loop device.
func smallDisk(t *testing.T) string {
	t.Helper()
	ctx := context.WithoutCancel(t.Context()) // for the cleanup as well
	if os.Geteuid() != 0 {
		t.Skip("only root can mount a small disk")
	}
	image, mounted := filepath.Join(outsideTempDir(t), "small.img"), outsideTempDir(t)
	if err := os.WriteFile(image, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(image, smallDiskMB<<20); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, "mkfs.ext4", "-q", image).CombinedOutput()
	if err == nil {
		out, err = exec.CommandContext(ctx, "mount", "-o", "loop", image, mounted).CombinedOutput()
	}
	if err != nil {
		t.Logf("no ext4 here, so a tmpfs: %v %s", err, out)
		out, err = exec.CommandContext(ctx, "mount", "-t", "tmpfs", "-o", fmt.Sprintf("size=%dm,mode=700", smallDiskMB), "small", mounted).CombinedOutput()
	}
	if err != nil {
		t.Fatalf("mount: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.CommandContext(ctx, "umount", mounted).CombinedOutput(); err != nil {
			t.Errorf("umount: %v\n%s", err, out)
		}
	})
	return mounted
}
