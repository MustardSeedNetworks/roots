// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package opendir

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAPipeIsRefusedAtOnce(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T, base string) error{
		"instead of the folder": func(t *testing.T, base string) error {
			dir := filepath.Join(base, "data")
			if err := os.Mkdir(dir, 0o700); err != nil {
				return err
			}
			parent, err := os.OpenRoot(base)
			if err != nil {
				return err
			}
			defer parent.Close()
			_, err = in(parent, "data", func() {
				if swapErr := errors.Join(os.Remove(dir), syscall.Mkfifo(dir, 0o600)); swapErr != nil {
					t.Error(swapErr)
				}
			})
			return err
		},
		"for Folder": func(t *testing.T, base string) error {
			pipe := filepath.Join(base, "data")
			if err := syscall.Mkfifo(pipe, 0o600); err != nil {
				t.Error(err)
			}
			_, err := Folder(pipe)
			return err
		},
		"instead of the one above": func(t *testing.T, base string) error {
			above := filepath.Join(base, "above")
			if err := syscall.Mkfifo(above, 0o600); err != nil {
				t.Error(err)
			}
			_, err := Open(filepath.Join(above, "data"))
			return err
		},
	}
	for name, open := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			base, opened := t.TempDir(), make(chan error, 1)
			go func() { opened <- open(t, base) }()
			select {
			case err := <-opened:
				if !errors.Is(err, syscall.ENOTDIR) {
					t.Errorf("got %v, want ENOTDIR", err)
				}
			case <-time.After(5 * time.Second):
				t.Error("no answer within five seconds")
			}
		})
	}
}
