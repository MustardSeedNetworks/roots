package msihelper

import (
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Which way of opening the program's file keeps it from being started, and which shows
// that it runs.
func TestProofALookRefusesAStart(t *testing.T) {
	_, program := installedProgram(t)
	name, err := windows.UTF16PtrFromString(program)
	if err != nil {
		t.Fatal(err)
	}
	const all = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	start := func() (func(), error) {
		cmd := exec.CommandContext(t.Context(), program, "serve")
		cmd.Env = append(os.Environ(), answerEnv+"=hangs")
		if err := cmd.Start(); err != nil {
			return func() {}, err
		}
		return func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }, nil
	}
	for _, way := range []struct {
		name   string
		access uint32
	}{
		{"write", windows.GENERIC_WRITE}, {"append", windows.FILE_APPEND_DATA}, {"delete", windows.DELETE},
		{"write attributes", windows.FILE_WRITE_ATTRIBUTES}, {"read attributes", windows.FILE_READ_ATTRIBUTES},
		{"delete and write attributes", windows.DELETE | windows.FILE_WRITE_ATTRIBUTES},
	} {
		handle, err := windows.CreateFile(name, way.access, all, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(way.name, err)
		}
		end, during := start()
		end()
		if err = windows.CloseHandle(handle); err != nil {
			t.Fatal(err)
		}
		for inUse(program) {
			time.Sleep(10 * time.Millisecond)
		}
		end, after := start()
		seen := tryOpen(program, way.access, all)
		end()
		for inUse(program) {
			time.Sleep(10 * time.Millisecond)
		}
		t.Logf("%s: a start meanwhile: %v; one after it: %v; the look while it runs: %v", way.name, during, after, seen)
		if after != nil || way.access == windows.GENERIC_WRITE && (!errors.Is(during, windows.ERROR_SHARING_VIOLATION) || seen == nil) {
			t.Errorf("%s is not what was expected", way.name)
		}
	}
	const looks = 1000
	began := time.Now()
	for range looks {
		_ = isStarted(program)
	}
	t.Logf("one look takes %s", time.Since(began)/looks)
}
