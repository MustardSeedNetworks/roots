// SPDX-License-Identifier: BUSL-1.1

//go:build !darwin && !windows

package openurl

import (
	"errors"
	"os/exec"
	"slices"
	"testing"
)

const link = "https://localhost:8443/"

func stub(t *testing.T, uid int, runErr error) *[]string {
	t.Helper()
	oldEUID, oldRun := euid, run
	t.Cleanup(func() { euid, run = oldEUID, oldRun })
	euid = func() int { return uid }
	var ran []string
	run = func(cmd *exec.Cmd) error {
		ran = cmd.Args
		return runErr
	}
	return &ran
}

func TestOpenAsUserRunsXDGOpen(t *testing.T) {
	ran := stub(t, 1000, nil)
	if err := Open(t.Context(), link); err != nil {
		t.Fatalf("Open = %v", err)
	}
	if want := []string{"xdg-open", link}; !slices.Equal(*ran, want) {
		t.Fatalf("ran %q, want %q", *ran, want)
	}
}

func TestOpenAsRootIsUnsupported(t *testing.T) {
	ran := stub(t, 0, nil)
	if err := Open(t.Context(), link); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Open as root = %v, want ErrUnsupported", err)
	}
	if *ran != nil {
		t.Fatalf("root ran %q", *ran)
	}
}

func TestOpenReportsXDGOpenFailure(t *testing.T) {
	boom := errors.New("exit status 3")
	stub(t, 1000, boom)
	if err := Open(t.Context(), link); !errors.Is(err, boom) {
		t.Fatalf("Open = %v, want it to wrap the xdg-open failure", err)
	}
}
