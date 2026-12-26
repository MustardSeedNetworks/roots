// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const rounds = 40

func twice(t *testing.T, program string) *exec.Cmd {
	t.Helper()
	commands := filepath.Join(t.TempDir(), "twice.cmd")
	line := `"` + program + `" serve` + "\r\n"
	if err := os.WriteFile(commands, []byte("@echo off\r\n"+line+line), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", commands)
	cmd.Env = append(os.Environ(), answerEnv+"=hangs")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// comes polls until a copy other than not is there: in use, seen, readable.
func comes(t *testing.T, program string, not uint32, watchFile bool) (used, seen, readable time.Duration, p process, why string) {
	t.Helper()
	began := time.Now()
	used, seen = -1, -1
	for time.Since(began) < 20*time.Second {
		if watchFile && used < 0 && inUse(program) {
			used = time.Since(began)
		}
		found, err := processes(func(path string) bool { return strings.EqualFold(path, program) })
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range found {
			if one.id == not {
				continue
			}
			if seen < 0 {
				seen = time.Since(began)
			}
			if _, err = argumentsOf(one.id); err == nil {
				return used, seen, time.Since(began), one, why
			}
			why = err.Error()
		}
	}
	t.Fatal("no copy came")
	return
}

func load(t *testing.T) {
	t.Helper()
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	for range 3 * runtime.NumCPU() {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
	}
}

func summary(name string, all []time.Duration) {
	slices.Sort(all)
	fmt.Printf("RESULT %-34s n=%d median=%s largest=%s\n", name, len(all), all[len(all)/2], all[len(all)-1])
}

func TestProof(t *testing.T) {
	for _, mode := range []string{"idle", "load"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "load" {
				load(t)
			}
			t.Run("copies", func(t *testing.T) { copies(t, mode) })
			t.Run("stop", func(t *testing.T) { stops(t, mode) })
		})
	}
}

func copies(t *testing.T, mode string) {
	var unseen, unread, gap, unread2 []time.Duration
	_, program := installedProgram(t)
	for range rounds {
		cmd := twice(t, program)
		used, seen, readable, first, why := comes(t, program, 0, true)
		if used >= 0 {
			unseen = append(unseen, seen-used)
		}
		unread = append(unread, readable-seen)
		if why != "" {
			fmt.Println("UNREADABLE first", mode, readable-seen, why)
		}
		if err := kill(first); err != nil {
			t.Error(err)
		}
		_, seen, readable, second, why := comes(t, program, first.id, false)
		gap = append(gap, seen)
		unread2 = append(unread2, readable-seen)
		if why != "" {
			fmt.Println("UNREADABLE second", mode, readable-seen, why)
		}
		if err := kill(second); err != nil {
			t.Error(err)
		}
		_ = cmd.Wait()
	}
	if len(unseen) > 0 {
		summary(mode+" in use, not yet seen", unseen)
	}
	summary(mode+" first seen, not yet readable", unread)
	summary(mode+" from end to next copy", gap)
	summary(mode+" next seen, not yet readable", unread2)
}

// stops is the failing test: what stopPrograms does as soon as the file is in use.
func stops(t *testing.T, mode string) {
	s, program := installedProgram(t)
	kinds := map[string]int{}
	for i := range rounds {
		var out strings.Builder
		s.out = &out
		cmd := twice(t, program)
		for !inUse(program) {
			time.Sleep(time.Millisecond)
		}
		atOnce, _ := processes(func(path string) bool { return strings.EqualFold(path, program) })
		var state []string
		for _, p := range atOnce {
			_, err := argumentsOf(p.id)
			state = append(state, fmt.Sprintf("pid %d arguments: %v", p.id, err))
		}
		began := time.Now()
		if err := stopPrograms(s); err != nil {
			t.Error(err)
		}
		took := time.Since(began)
		time.Sleep(time.Second)
		left, _ := processes(func(path string) bool { return strings.EqualFold(path, program) })
		kind := fmt.Sprintf("ended %d, left %d", strings.Count(out.String(), "Ending "), len(left))
		kinds[kind]++
		if len(left) > 0 {
			fmt.Println("LEFT", mode, i, kind, took, state, strings.ReplaceAll(out.String(), "\n", " | "))
		}
		for len(left) > 0 {
			for _, p := range left {
				_ = kill(p)
			}
			time.Sleep(300 * time.Millisecond)
			left, _ = processes(func(path string) bool { return strings.EqualFold(path, program) })
		}
		_ = cmd.Wait()
	}
	fmt.Println("RESULT", mode, "stopPrograms", kinds)
}
