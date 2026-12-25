// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// The service's account owns the data directory. Whatever it puts in the place
// of an update file, a run started as root must not wait for it.
func TestUpdateFilesAreRegularFiles(t *testing.T) {
	things := map[string]func(t *testing.T, path string){
		"pipe": func(t *testing.T, path string) {
			t.Helper()
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"socket": func(t *testing.T, path string) {
			t.Helper()
			t.Chdir(filepath.Dir(path)) // a socket's path has to be short
			listener, err := new(net.ListenConfig).Listen(t.Context(), "unix", filepath.Base(path))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
		},
		"directory": func(t *testing.T, path string) {
			t.Helper()
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"link to a pipe": func(t *testing.T, path string) {
			t.Helper()
			if err := syscall.Mkfifo(path+".pipe", 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Base(path)+".pipe", path); err != nil {
				t.Fatal(err)
			}
		},
		"link to nothing": func(t *testing.T, path string) {
			t.Helper()
			if err := os.Symlink("nothing", path); err != nil {
				t.Fatal(err)
			}
		},
	}
	files := map[string]func(dataDir string) error{
		update.SettingsName: func(dir string) error { _, err := update.LoadSettings(dir); return err },
		update.StatusName:   func(dir string) error { _, _, err := update.LoadStatus(dir); return err },
		update.RollbackName: func(dir string) error { _, _, err := update.LoadRollbackPoint(dir, "0.29.0"); return err },
		update.RequestName:  func(dir string) error { _, _, err := update.PendingRequest(dir); return err },
	}
	for name, read := range files {
		for thing, put := range things {
			t.Run(name+" is a "+thing, func(t *testing.T) {
				dir := t.TempDir()
				put(t, filepath.Join(dir, name))
				err := within(t, func() error { return read(dir) })
				if err == nil || !strings.Contains(err.Error(), "read "+name+": it is a link or not a regular file") {
					t.Errorf("read = %v, want it refused by name", err)
				}
			})
		}
	}
}

// A request nobody can read is used up all the same, or every scheduled run
// would find it again.
func TestAPipeInPlaceOfTheRequestIsRemoved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, update.RequestName)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	err := within(t, func() error { _, _, err := update.TakeRequest(dir); return err })
	if err == nil {
		t.Error("the pipe was taken for a request")
	}
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("it is still there: %v", err)
	}
}

// within fails the test when fn waits for something that never comes.
func within(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("it waits")
		return nil
	}
}
