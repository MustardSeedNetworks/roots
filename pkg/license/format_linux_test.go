// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// A service opens every file in its directories when it starts. So a new key must repair a
// state that only root can read, and must not leave that file under another name.
func TestServiceAccountReplacesAStateOfRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can be another account")
	}
	const account = 61001
	pub, priv := internalTestKeyPair(t)
	dir := t.TempDir()
	file := filepath.Join(dir, internalTestPolicy().LicenseFileName)
	err := errors.Join(os.WriteFile(file, []byte("of root"), 0o600), os.Chown(dir, account, account),
		chmod(filepath.Dir(dir), 0o755))
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error)
	go func() {
		runtime.LockOSThread() // never unlocked, so the thread ends with its account
		for _, call := range []uintptr{syscall.SYS_SETRESGID, syscall.SYS_SETRESUID} {
			if _, _, errno := syscall.RawSyscall(call, account, account, account); errno != 0 {
				ended <- errno
				return
			}
		}
		m, openErr := NewManagerWithDir(NewVerifier(pub, internalTestPolicy()), internalTestPolicy(), dir, securedir.Options{})
		if openErr == nil && m.LoadStatus() != StatusUnreadable {
			openErr = errors.New("read as " + m.LoadStatus().String())
		}
		if openErr == nil && !m.Activate(internalSignToken(t, priv, 2, 0)).Success {
			openErr = errors.New("not activated")
		}
		ended <- errors.Join(openErr, securedir.Verify(dir, securedir.Options{}))
	}()
	if err = <-ended; err != nil {
		t.Error(err)
	}
	if len(unreadStates(t, dir)) != 0 {
		t.Error("a file that the service cannot open was kept")
	}
}

func chmod(path string, perm fs.FileMode) error { return os.Chmod(path, perm) }
