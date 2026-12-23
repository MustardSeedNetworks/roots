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
	info, err := os.Lstat(dataDir)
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

// checkPrivateDir refuses dir unless it is a real directory that this
// process's user owns and nobody else can write or read.
func checkPrivateDir(dir string, _ securedir.Options) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || int(st.Uid) != os.Geteuid() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is not a directory only this user can use (%v)", dir, info.Mode())
	}
	return nil
}
