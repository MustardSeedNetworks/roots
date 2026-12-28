// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// smallDisk mounts a file system of its own.
func smallDisk(t *testing.T, megabytes int) string {
	t.Helper()
	ctx := context.WithoutCancel(t.Context()) // for the cleanup as well
	image, mounted := filepath.Join(outsideTempDir(t), "small.dmg"), outsideTempDir(t)
	hdiutil := func(args ...string) (string, error) {
		var stderr strings.Builder
		cmd := exec.CommandContext(ctx, "hdiutil", args...)
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("hdiutil %v: %w\n%s%s", args, err, out, stderr.String())
		}
		return string(out), nil
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := hdiutil(args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run("create", "-megabytes", strconv.Itoa(megabytes), "-fs", "APFS", "-volname", "small", image)
	attached := strings.Fields(run("attach", "-nobrowse", "-owners", "on", "-mountpoint", mounted, image))
	if len(attached) == 0 || !strings.HasPrefix(attached[0], "/dev/disk") {
		t.Fatalf("hdiutil attach names no device: %q", attached)
	}
	t.Cleanup(func() {
		// The system can keep a disk busy for a while after its last file was closed.
		// A detach that fails can have unmounted it already, and then only the device
		// still names it.
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
			_, err := hdiutil("detach", "-force", attached[0])
			if err == nil {
				return
			}
			// It can also have detached the disk and failed all the same.
			if images, infoErr := hdiutil("info"); infoErr == nil && !strings.Contains(images, image) {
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
