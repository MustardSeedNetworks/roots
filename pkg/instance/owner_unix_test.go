// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package instance_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// Root takes the lock on the service account's directory to back it up. The
// file it creates must be one the service can open at its next start.
func TestAcquireAsRootLeavesTheLockToTheService(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	const service = 1234
	dir := t.TempDir()
	if err := os.Chown(dir, service, service); err != nil {
		t.Fatal(err)
	}
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, instance.LockFileName))
	if err != nil {
		t.Fatal(err)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Uid != service {
		t.Errorf("lock owner = %+v, want uid %d", info.Sys(), service)
	}
}
