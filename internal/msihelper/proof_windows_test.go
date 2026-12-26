// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	rounds   = 30
	shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// fileProcessIDsUsingFile is FileProcessIdsUsingFileInformation.
	fileProcessIDsUsingFile = 47
)

func opened(path string, access, share uint32) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, 0, 0)
	if err == nil {
		_ = windows.CloseHandle(handle)
	}
	return err
}

func users(path string) ([]uint32, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, shareAll, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	var iosb windows.IO_STATUS_BLOCK
	buffer := make([]uintptr, 256)
	size := uint32(len(buffer)) * uint32(unsafe.Sizeof(buffer[0]))
	err = windows.NtQueryInformationFile(handle, &iosb, (*byte)(unsafe.Pointer(&buffer[0])), size, fileProcessIDsUsingFile)
	if err != nil {
		return nil, err
	}
	var ids []uint32
	for _, id := range buffer[1 : 1+uint32(buffer[0])] {
		ids = append(ids, uint32(id))
	}
	return ids, nil
}

func others(path string) (bool, string) {
	ids, err := users(path)
	if err != nil {
		return false, err.Error()
	}
	ids = slices.DeleteFunc(ids, func(id uint32) bool { return id == uint32(os.Getpid()) })
	var names []string
	for _, id := range ids {
		by, nameErr := programOf(id)
		names = append(names, fmt.Sprintf("%d %s %v", id, filepath.Base(by), nameErr))
	}
	return len(ids) > 0, strings.Join(names, ", ")
}

func busy(access, share uint32) func(string) (bool, string) {
	return func(path string) (bool, string) {
		err := opened(path, access, share)
		if err == nil {
			return false, ""
		}
		return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED), err.Error()
	}
}

func fresh(t *testing.T, dir string, n int) string {
	t.Helper()
	own, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(own)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fmt.Sprintf("fresh%d-%s.exe", n, rand.Text()[:6]))
	if err = os.WriteFile(path, append(data, rand.Text()...), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProof(t *testing.T) {
	looks := []struct {
		name string
		look func(string) (bool, string)
	}{
		{"exclusive", busy(windows.GENERIC_READ|windows.GENERIC_WRITE, 0)},
		{"write, all shared", busy(windows.GENERIC_WRITE, shareAll)},
		{"read, all shared", busy(windows.GENERIC_READ, shareAll)},
		{"who uses it", others},
	}
	for _, l := range looks {
		t.Run(l.name, func(t *testing.T) {
			dir := t.TempDir()
			var window []time.Duration
			var missed, refused, runningUnseen, stranger, idleBusy int
			notes := map[string]int{}
			for n := range rounds {
				path := fresh(t, dir, n)
				if yes, why := l.look(path); yes {
					idleBusy++
					notes["not started: "+why]++
				}
				cmd := exec.CommandContext(t.Context(), path, "serve")
				cmd.Env = append(os.Environ(), answerEnv+"=hangs")
				started := make(chan error, 1)
				began := time.Now()
				go func() { started <- cmd.Start() }()
				first, seen := time.Duration(-1), time.Duration(-1)
				var startErr error
				waiting := true
				for seen < 0 && startErr == nil && time.Since(began) < 10*time.Second {
					yes, why := l.look(path)
					at := time.Since(began)
					found, _ := processes(func(p string) bool { return strings.EqualFold(p, path) })
					if len(found) > 0 {
						seen = time.Since(began)
					} else if yes && first < 0 {
						first = at
						notes["before it is seen: "+why]++
					}
					if waiting {
						select {
						case startErr = <-started:
							waiting = false
						default:
						}
					}
				}
				if waiting && startErr == nil {
					startErr = <-started
				}
				if startErr != nil {
					refused++
					notes["start: "+startErr.Error()[max(0, len(startErr.Error())-70):]]++
					continue
				}
				if first < 0 {
					missed++
				} else {
					window = append(window, seen-first)
				}
				if yes, _ := l.look(path); !yes {
					runningUnseen++
				}
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				reader, err := os.Open(path)
				if err != nil {
					t.Error(err)
					continue
				}
				if yes, why := l.look(path); yes {
					stranger++
					notes["somebody reads: "+why]++
				}
				_ = reader.Close()
			}
			var largest time.Duration
			if len(window) > 0 {
				largest = slices.Max(window)
			}
			fmt.Printf("RESULT %-18s rounds=%d saw it before the process=%d (largest %s) saw nothing=%d start refused=%d running but unseen=%d reader reported=%d busy without start=%d\n",
				l.name, rounds, len(window), largest, missed, refused, runningUnseen, stranger, idleBusy)
			for note, n := range notes {
				if n > 2 || strings.HasPrefix(note, "start") {
					fmt.Printf("NOTE %s | %d times | %s\n", l.name, n, note)
				}
			}
		})
	}
}
