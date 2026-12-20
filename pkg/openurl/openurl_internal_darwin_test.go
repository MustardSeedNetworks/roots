// SPDX-License-Identifier: BUSL-1.1

package openurl

import (
	"errors"
	"os/exec"
	"slices"
	"testing"
)

const link = "https://localhost:8445/setup#code=ABCDE"

func stub(t *testing.T, uid int, console uint32, consoleErr error) *[]string {
	t.Helper()
	oldEUID, oldConsole, oldRun := euid, consoleOwner, run
	t.Cleanup(func() { euid, consoleOwner, run = oldEUID, oldConsole, oldRun })
	euid = func() int { return uid }
	consoleOwner = func() (uint32, error) { return console, consoleErr }
	var ran []string
	run = func(cmd *exec.Cmd) error { ran = cmd.Args; return nil }
	return &ran
}

func TestOpenDarwin(t *testing.T) {
	t.Run("user process opens directly", func(t *testing.T) {
		ran := stub(t, 501, 501, nil)
		if err := Open(t.Context(), link); err != nil {
			t.Fatal(err)
		}
		if want := []string{"/usr/bin/open", link}; !slices.Equal(*ran, want) {
			t.Fatalf("ran %q; want %q", *ran, want)
		}
	})
	t.Run("root opens as the console user", func(t *testing.T) {
		ran := stub(t, 0, 501, nil)
		if err := Open(t.Context(), link); err != nil {
			t.Fatal(err)
		}
		want := []string{"/bin/launchctl", "asuser", "501", "/usr/bin/sudo", "-u", "#501", "--", "/usr/bin/open", link}
		if !slices.Equal(*ran, want) {
			t.Fatalf("ran %q; want %q", *ran, want)
		}
	})
	t.Run("login window", func(t *testing.T) {
		ran := stub(t, 0, 0, nil)
		if err := Open(t.Context(), link); !errors.Is(err, ErrNoConsoleUser) {
			t.Fatalf("Open = %v; want ErrNoConsoleUser", err)
		}
		if *ran != nil {
			t.Fatalf("ran %q with nobody at the console", *ran)
		}
	})
	t.Run("console unreadable", func(t *testing.T) {
		boom := errors.New("boom")
		stub(t, 0, 0, boom)
		if err := Open(t.Context(), link); !errors.Is(err, boom) {
			t.Fatalf("Open = %v; want %v", err, boom)
		}
	})
}
