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
// tmpfs in a container, which has no loop device. CI has to use ext4. With
// SMALL_DISK=btrfs or btrfs-mixed it is that one, for the tests of the mark. The others
// need ext4: copies share their blocks on btrfs, so the copy that they expect not to fit
// does.
func smallDisk(t *testing.T, megabytes int) string {
	t.Helper()
	ctx := context.WithoutCancel(t.Context()) // for the cleanup as well
	if os.Geteuid() != 0 {
		t.Skip("only root can mount a small disk")
	}
	image, mounted := filepath.Join(outsideTempDir(t), "small.img"), outsideTempDir(t)
	if err := os.WriteFile(image, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	size, format := int64(megabytes)<<20, []string{"mkfs.ext4", "-q", image}
	asked := os.Getenv("SMALL_DISK")
	switch asked { // btrfs keeps more for itself
	case "btrfs":
		size, format = 600<<20, []string{"mkfs.btrfs", "-q", image}
	case "btrfs-mixed":
		size, format = 600<<20, []string{"mkfs.btrfs", "-q", "--mixed", image}
	}
	if err := os.Truncate(image, size); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, format[0], format[1:]...).CombinedOutput()
	if err == nil {
		out, err = exec.CommandContext(ctx, "mount", "-o", "loop", image, mounted).CombinedOutput()
	}
	switch {
	case err == nil:
		t.Log("the small disk is from", format[0])
	case os.Getenv("CI") != "" || asked != "":
		t.Fatalf("no small disk here, and nothing else tests a full one: %v\n%s", err, out)
	default:
		t.Logf("no ext4 here, so a tmpfs: %v %s", err, out)
		out, err = exec.CommandContext(ctx, "mount", "-t", "tmpfs", "-o", fmt.Sprintf("size=%dm,mode=700", megabytes), "small", mounted).CombinedOutput()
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
