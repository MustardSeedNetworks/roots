// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// smallDisk attaches a virtual disk with an NTFS volume of its own, which only an
// administrator can.
func smallDisk(t *testing.T, megabytes int) string {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		if os.Getenv("CI") != "" {
			t.Fatal("only an administrator can attach a small disk, and nothing else tests a full one on Windows")
		}
		t.Skip("only an administrator can attach a small disk")
	}
	ctx := context.WithoutCancel(t.Context()) // for the cleanup as well
	try := func(name string, args ...string) error {
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s %v: %w\n%s", name, args, err, out)
		}
		return nil
	}
	run := func(name string, args ...string) {
		t.Helper()
		if err := try(name, args...); err != nil {
			t.Fatal(err)
		}
	}
	dir := outsideTempDir(t)
	image := filepath.Join(dir, "small.vhd")
	tryDiskpart := func(lines ...string) error {
		t.Helper()
		script := filepath.Join(dir, "script.txt")
		writeFile(t, script, strings.Join(lines, "\r\n"))
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
			err := try("diskpart", "/s", script)
			if err == nil || !strings.Contains(err.Error(), "error starting the disk management services") || time.Now().After(deadline) {
				return err // such a script has done nothing yet
			}
		}
	}
	diskpart := func(lines ...string) {
		t.Helper()
		if err := tryDiskpart(lines...); err != nil {
			t.Fatal(err)
		}
	}
	diskpart(fmt.Sprintf(`create vdisk file="%s" maximum=%d type=expandable`, image, megabytes))
	t.Cleanup(func() { diskpart(fmt.Sprintf(`select vdisk file="%s"`, image), "detach vdisk noerr") })
	diskpart(fmt.Sprintf(`select vdisk file="%s"`, image), "attach vdisk",
		"create partition primary", "format fs=ntfs quick")
	volume := takeLetter(t, func(letter string) error {
		return tryDiskpart(fmt.Sprintf(`select vdisk file="%s"`, image), "select partition 1", "assign letter="+letter)
	})
	// pkg/update refuses a folder that others can change, as anyone can a new volume.
	const admins, system = "*S-1-5-32-544", "*S-1-5-18"
	run("icacls", volume, "/setowner", admins)
	run("icacls", volume, "/inheritance:r", "/grant:r", admins+":(OI)(CI)F", system+":(OI)(CI)F",
		"/remove", "*S-1-1-0", "*S-1-3-0", "*S-1-5-11", "*S-1-5-32-545")
	return volume
}

// takeLetter tries the free drive letters until assign gets one. Another test process may
// take a letter between the look and the assignment.
func takeLetter(t *testing.T, assign func(letter string) error) string {
	t.Helper()
	const letterTaken = 0x8004255c // VDS_E_DRIVE_LETTER_NOT_FREE
	for letter := 'Z'; letter > 'D'; letter-- {
		volume := string(letter) + `:\`
		if _, err := os.Stat(volume); err == nil {
			continue
		}
		err := assign(string(letter))
		if err == nil {
			return volume
		}
		if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != letterTaken {
			t.Fatal(err)
		}
	}
	t.Fatal("every drive letter is taken")
	return ""
}
