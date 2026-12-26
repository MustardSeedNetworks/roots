// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

const serviceAccount = 61001

// asService calls do as the service's account. Only its thread changes to that, and it
// ends with the goroutine, which never unlocks it.
func asService(t *testing.T, do func() error) error {
	t.Helper()
	ended := make(chan error)
	go func() {
		runtime.LockOSThread()
		for _, call := range []uintptr{syscall.SYS_SETRESGID, syscall.SYS_SETRESUID} {
			if _, _, errno := syscall.RawSyscall(call, serviceAccount, serviceAccount, serviceAccount); errno != 0 {
				ended <- errno
				return
			}
		}
		ended <- do()
	}()
	return <-ended
}

// root writes the mark, and the service has to be able to take it.
func TestServiceAccountTakesTheMark(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can be another account")
	}
	f := marking(t)
	for dir := filepath.Dir(f.dataDir); dir != filepath.Clean(os.TempDir()); dir = filepath.Dir(dir) {
		if err := chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.OpenRoot(f.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	err = fs.WalkDir(data.FS(), ".", func(path string, _ fs.DirEntry, err error) error {
		return errors.Join(err, data.Lchown(path, serviceAccount, serviceAccount))
	})
	if err != nil {
		t.Fatal(err)
	}
	f.healthy = func(string) bool {
		mark := filepath.Join(f.dataDir, unansweredFile)
		info, err := os.Lstat(mark)
		if err != nil {
			t.Fatal(err)
		}
		if owner := info.Sys().(*syscall.Stat_t); owner.Uid != serviceAccount || owner.Gid != serviceAccount || info.Mode() != 0o600 {
			t.Errorf("the mark is %d:%d, %v", owner.Uid, owner.Gid, info.Mode())
		}
		// Commands of that account cannot see the updater's folder.
		if err = asService(t, func() error { return update.CheckFinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) }); !errors.Is(err, update.ErrUnfinished) && !errors.Is(err, update.ErrDataInUse) {
			t.Errorf("CheckFinished = %v", err)
		}
		if err = asService(t, f.answer); err != nil {
			t.Errorf("Answering: %v", err)
		}
		if left := f.marks(t); len(left) != 0 {
			t.Errorf("left: %v", left)
		}
		return true
	}
	if _, err := f.updater.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The command writes this after the updater.
	if err := update.SaveStatus(f.dataDir, update.Status{Outcome: update.OutcomeInstalled, From: "0.28.0", To: "0.29.0"}); err != nil {
		t.Fatal(err)
	}
	if err := asService(t, func() error { return update.CheckFinished(f.updater.Product, f.dataDir, f.updater.DataDirTrust) }); err != nil {
		t.Errorf("CheckFinished after the update = %v", err)
	}
}
