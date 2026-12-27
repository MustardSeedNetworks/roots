// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// openNonblock makes opening a pipe return at once instead of waiting for its
// other end.
const openNonblock = syscall.O_NONBLOCK

// ShareWithDataDir gives path the owner of the data directory.
func ShareWithDataDir(path, dataDir string) error {
	folder, err := RealDataDir(dataDir)
	if err != nil {
		return err
	}
	info, err := os.Lstat(folder)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return os.Lchown(path, int(st.Uid), int(st.Gid))
}

// shareInDataDir gives name in the opened data directory the directory's
// owner.
func shareInDataDir(root *os.Root, name string) error {
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return root.Lchown(name, int(st.Uid), int(st.Gid))
}

// makeStateDir creates dst for a copy of src.
func makeStateDir(_ *os.Root, dst string, perm fs.FileMode) error { return os.Mkdir(dst, perm) }

// copyAccess gives the copy the original's owner: the update runs as root,
// and a restored state directory the daemon's account cannot write would
// stop it starting.
func copyAccess(_, dst *os.Root, name string, info fs.FileInfo) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return dst.Lchown(name, int(st.Uid), int(st.Gid))
}

// makePrivateDir creates path, which must not exist, for this process's user
// alone.
func makePrivateDir(path string, _ securedir.Options) error { return os.Mkdir(path, 0o700) }

// checkOpenedPrivateDir refuses a directory unless this process's user owns it
// and nobody else can write or read it.
func checkOpenedPrivateDir(root *os.Root, dir string, _ securedir.Options) error {
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is not a directory only this user can use (%v)", dir, info.Mode())
	}
	return nil
}

// checkOwnFile refuses a file unless uid owns it and nobody else can write to it.
func checkOwnFile(info fs.FileInfo, uid int) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != uid || info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s is not a file only user %d can write (%v)", info.Name(), uid, info.Mode())
	}
	return nil
}

// ownDir reports whether this process's user owns the directory, whoever else may
// use it.
func ownDir(root *os.Root, _ string, _ securedir.Options) bool {
	info, err := root.Stat(".")
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}
