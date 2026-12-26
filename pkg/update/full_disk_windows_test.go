// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// smallDisk attaches a virtual disk with an NTFS volume of its own, which only an
// administrator can.
func smallDisk(t *testing.T) string {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		if os.Getenv("CI") != "" {
			t.Fatal("only an administrator can attach a small disk, and nothing else tests a full one on Windows")
		}
		t.Skip("only an administrator can attach a small disk")
	}
	ctx := context.WithoutCancel(t.Context()) // for the cleanup as well
	run := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(ctx, name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	dir, volume := outsideTempDir(t), freeLetter(t)
	image := filepath.Join(dir, "small.vhd")
	diskpart := func(lines ...string) {
		t.Helper()
		script := filepath.Join(dir, "script.txt")
		writeFile(t, script, strings.Join(lines, "\r\n"))
		run("diskpart", "/s", script)
	}
	diskpart(fmt.Sprintf(`create vdisk file="%s" maximum=%d type=expandable`, image, smallDiskMB))
	t.Cleanup(func() { diskpart(fmt.Sprintf(`select vdisk file="%s"`, image), "detach vdisk noerr") })
	diskpart(fmt.Sprintf(`select vdisk file="%s"`, image), "attach vdisk",
		"create partition primary", "format fs=ntfs quick", "assign letter="+volume[:1])
	// pkg/update refuses a folder that others can change, as anyone can a new volume.
	const admins, system = "*S-1-5-32-544", "*S-1-5-18"
	run("icacls", volume, "/setowner", admins)
	run("icacls", volume, "/inheritance:r", "/grant:r", admins+":(OI)(CI)F", system+":(OI)(CI)F",
		"/remove", "*S-1-1-0", "*S-1-3-0", "*S-1-5-11", "*S-1-5-32-545")
	return volume
}

func freeLetter(t *testing.T) string {
	t.Helper()
	for letter := 'Z'; letter > 'D'; letter-- {
		volume := string(letter) + `:\`
		if _, err := os.Stat(volume); err != nil {
			return volume
		}
	}
	t.Fatal("every drive letter is taken")
	return ""
}
